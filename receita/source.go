// Package receita discovers and collects the Receita Federal CNPJ ZIP inventory.
package receita

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

const DefaultOrigin = "https://arquivos.receitafederal.gov.br/index.php/s/YggdBLfdninEJX9"

type Config struct {
	Origin      string
	Attempts    int
	Timeout     time.Duration
	MaxFile     int64
	MaxTotal    int64
	MaxExpanded int64
	Force       bool
}

func DefaultConfig() Config {
	return Config{
		Origin: DefaultOrigin, Attempts: 3, Timeout: 2 * time.Hour,
		MaxFile: 5 << 30, MaxTotal: 16 << 30, MaxExpanded: 64 << 30,
	}
}

type Client struct {
	config Config
	root   *url.URL
	http   *http.Client
}

func New(cfg Config) (*Client, error) {
	if cfg.Attempts < 1 || cfg.Attempts > 10 || cfg.Timeout <= 0 ||
		cfg.MaxFile <= 0 || cfg.MaxTotal <= 0 || cfg.MaxExpanded <= 0 {
		return nil, errors.New("use 1 a 10 tentativas, timeout e limites de bytes positivos")
	}
	u, err := url.Parse(cfg.Origin)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return nil, errors.New("origem inválida, use URL do compartilhamento ou raiz WebDAV sem credenciais, parâmetros ou fragmentos")
	}
	local := u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return nil, errors.New("use HTTPS ou servidor HTTP de loopback")
	}
	// Public Nextcloud share links are HTML applications. Resolve the directory
	// on the same server and preserve any installation prefix.
	base := strings.TrimRight(u.Path, "/")
	if prefix, token, found := strings.Cut(base, "/s/"); found {
		if token == "" || strings.Contains(token, "/") || token == "." || token == ".." {
			return nil, errors.New("caminho do compartilhamento inválido")
		}
		base = strings.TrimSuffix(prefix, "/index.php") + "/public.php/dav/files/" + token
	}
	u.Path, u.RawPath = base+"/", ""
	h := &http.Client{Timeout: cfg.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	return &Client{config: cfg, root: u, http: h}, nil
}

// request retries transport errors, temporary HTTP failures and interrupted
// responses. Each attempt receives an independent body and closes it here.
func (c *Client) request(ctx context.Context, method, target, etag string, consume func(*http.Response) error) error {
	var err error
	for attempt := 0; attempt < c.config.Attempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second << min(attempt-1, 4)):
			}
		}
		req, e := http.NewRequestWithContext(ctx, method, target, nil)
		if e != nil {
			return e
		}
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		req.Header.Set("Accept-Encoding", "identity")
		expected := http.StatusOK
		if method == "PROPFIND" {
			req.Header.Set("Depth", "1")
			expected = http.StatusMultiStatus
		} else if strongETag(etag) {
			req.Header.Set("If-Match", etag)
		}
		var res *http.Response
		res, err = c.http.Do(req)
		if err != nil {
			continue
		}
		if res.StatusCode != expected {
			res.Body.Close()
			err = fmt.Errorf("%s %s: HTTP %d", method, target, res.StatusCode)
			if res.StatusCode >= 500 || res.StatusCode == 429 || res.StatusCode == 408 {
				continue
			}
			return err
		}
		err = consume(res)
		res.Body.Close()
		if err == nil {
			return nil
		}
		if !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, errRead) {
			return err
		}
	}
	return err
}

func strongETag(tag string) bool {
	return len(tag) > 2 && tag[0] == '"' && tag[len(tag)-1] == '"' && !strings.ContainsAny(tag[1:len(tag)-1], "\"\r\n")
}

var errRead = errors.New("falha de leitura remota")

type properties struct {
	Collection *struct{} `xml:"resourcetype>collection"`
	Size       int64     `xml:"getcontentlength"`
	ETag       string    `xml:"getetag"`
	Modified   string    `xml:"getlastmodified"`
}

type multiStatus struct {
	XMLName   xml.Name `xml:"DAV: multistatus"`
	Responses []struct {
		Href  string `xml:"href"`
		Stats []struct {
			Status string     `xml:"status"`
			Props  properties `xml:"prop"`
		} `xml:"propstat"`
	} `xml:"response"`
}

func (c *Client) directory(ctx context.Context, dir *url.URL) (map[string]properties, error) {
	var doc multiStatus
	err := c.request(ctx, "PROPFIND", dir.String(), "", func(res *http.Response) error {
		const maxListing = 4 << 20
		b, err := io.ReadAll(io.LimitReader(res.Body, maxListing+1))
		if err != nil {
			return fmt.Errorf("%w: %w", errRead, err)
		}
		if len(b) > maxListing {
			return errors.New("listagem WebDAV maior que 4 MiB")
		}
		return xml.Unmarshal(b, &doc)
	})
	if err != nil {
		return nil, fmt.Errorf("listagem %s: %w", dir, err)
	}
	entries := make(map[string]properties)
	for _, item := range doc.Responses {
		ref, err := url.Parse(item.Href)
		if err != nil || item.Href == "" || ref.User != nil || ref.RawQuery != "" || ref.Fragment != "" {
			return nil, errors.New("href WebDAV inválido")
		}
		u := dir.ResolveReference(ref)
		if u.Host != dir.Host || u.Scheme != dir.Scheme || !strings.HasPrefix(u.Path+"/", dir.Path) {
			return nil, errors.New("href fora da origem WebDAV")
		}
		if strings.TrimSuffix(u.Path, "/") == strings.TrimSuffix(dir.Path, "/") {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(u.Path, dir.Path), "/")
		if name == "" || strings.ContainsAny(name, "/\\") || name == "." || name == ".." {
			return nil, errors.New("caminho WebDAV inválido")
		}
		if _, dup := entries[name]; dup {
			return nil, fmt.Errorf("inventário duplicado: %q", name)
		}
		for _, stat := range item.Stats {
			if fields := strings.Fields(stat.Status); len(fields) > 1 && fields[1] == "200" {
				entries[name] = stat.Props
				break
			}
		}
		if _, ok := entries[name]; !ok {
			return nil, fmt.Errorf("propriedades indisponíveis: %q", name)
		}
	}
	return entries, nil
}

func validPeriod(s string) bool {
	_, err := time.Parse("2006-01", s)
	return err == nil && len(s) == 7
}

// Periods returns the available months in ascending order.
func (c *Client) Periods(ctx context.Context) ([]string, error) {
	entries, err := c.directory(ctx, c.root)
	if err != nil {
		return nil, err
	}
	var periods []string
	for name, p := range entries {
		if p.Collection != nil && validPeriod(name) {
			periods = append(periods, name)
		}
	}
	if len(periods) == 0 {
		return nil, errors.New("nenhuma competência encontrada na origem")
	}
	sort.Strings(periods)
	return periods, nil
}

type Manifest struct {
	Period   string    `json:"competencia"`
	Origin   string    `json:"origem"`
	Observed time.Time `json:"observado_em"`
	Files    []File    `json:"arquivos"`
}

type File struct {
	Kind     string `json:"tipo"`
	Name     string `json:"nome"`
	Path     string `json:"caminho,omitempty"`
	URL      string `json:"url"`
	Size     int64  `json:"tamanho"`
	SHA256   string `json:"sha256,omitempty"`
	ETag     string `json:"etag,omitempty"`
	Modified string `json:"modificado_em,omitempty"`
}

// expectedInventory pins even the last numbered part, which cannot be
// detected as missing by looking for gaps in a directory listing.
func expectedInventory() map[string]string {
	names := make(map[string]string)
	for _, name := range []string{"Empresas", "Estabelecimentos", "Socios"} {
		for i := 0; i < 10; i++ {
			names[fmt.Sprintf("%s%d.zip", name, i)] = strings.ToLower(name)
		}
	}
	for _, name := range []string{"Simples", "Cnaes", "Municipios", "Paises", "Naturezas", "Qualificacoes", "Motivos"} {
		names[name+".zip"] = strings.ToLower(name)
	}
	return names
}

// List retrieves a complete, validated inventory without downloading ZIPs.
// An empty period selects the newest directory, even if incomplete.
func (c *Client) List(ctx context.Context, period string) (Manifest, error) {
	if period == "" {
		periods, err := c.Periods(ctx)
		if err != nil {
			return Manifest{}, err
		}
		period = periods[len(periods)-1]
	}
	if !validPeriod(period) {
		return Manifest{}, errors.New("competência inválida, use YYYY-MM")
	}
	dir := c.root.JoinPath(period + "/")
	entries, err := c.directory(ctx, dir)
	if err != nil {
		return Manifest{}, err
	}
	m := Manifest{Period: period, Origin: c.config.Origin, Observed: time.Now().UTC()}
	expected := expectedInventory()
	var problems []string
	var total int64
	for name, p := range entries {
		kind, ok := expected[name]
		if !ok || p.Collection != nil {
			problems = append(problems, fmt.Sprintf("item inesperado %q", name))
			continue
		}
		delete(expected, name)
		if p.Size <= 0 || p.Size > c.config.MaxFile || p.Size > c.config.MaxTotal-total {
			return Manifest{}, fmt.Errorf("%s: tamanho inválido ou limite de bytes excedido (%d)", name, p.Size)
		}
		total += p.Size
		m.Files = append(m.Files, File{
			Kind: kind, Name: name, Size: p.Size, URL: dir.JoinPath(name).String(),
			ETag: p.ETag, Modified: p.Modified,
		})
	}
	for name := range expected {
		problems = append(problems, "arquivo ausente "+name)
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return Manifest{}, fmt.Errorf("inventário alterado em %s: %s", period, strings.Join(problems, ", "))
	}
	sort.Slice(m.Files, func(i, j int) bool { return m.Files[i].Name < m.Files[j].Name })
	return m, nil
}
