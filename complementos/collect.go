// Package complementos collects public corporate evidence as one JSONL snapshot per source.
package complementos

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type Config struct {
	Source, Period, Output string
	Input, Batch           string // Optional local file and PGFN União subset (sida or prev).
	Pages, PageSize        int
	MaxMiB                 int64
	Client                 *http.Client
}

type Metadata struct {
	Source    string `json:"fonte"`
	Origin    string `json:"origem"`
	Period    string `json:"competencia"`
	Collected string `json:"coletado_em"`
	Coverage  string `json:"cobertura"`
	Scope     string `json:"escopo"`
}

type Record struct {
	CNPJ      string `json:"cnpj"`
	Reference string `json:"referencia"`
	Status    string `json:"situacao"`
	URL       string `json:"url,omitempty"`
}

type collection struct {
	Config
	meta    Metadata
	encode  *json.Encoder
	skipped int
}

const pgfn = "https://www.gov.br/pgfn/pt-br/assuntos/divida-ativa-da-uniao/transparencia-fiscal-1/dados-abertos"
const pncp = "https://pncp.gov.br/api/consulta/v1/contratos"

var quarter = regexp.MustCompile(`^[0-9]{4}-Q[1-4]$`)

type batch struct{ kind, url string }

func (c *collection) plan() ([]batch, error) {
	if c.Output == "" || c.MaxMiB < 1 || c.MaxMiB > 8192 {
		return nil, errors.New("informe -out e limite de 1 a 8192 MiB")
	}
	if c.Batch != "" && c.Source != "pgfn_uniao" {
		return nil, errors.New("-lote só vale para pgfn_uniao")
	}
	if c.Input != "" {
		a, err := filepath.Abs(c.Input)
		b, err2 := filepath.Abs(c.Output)
		if err != nil || err2 != nil || strings.EqualFold(a, b) {
			return nil, errors.New("entrada e saída devem ser distintas")
		}
	}
	c.meta = Metadata{Source: c.Source, Period: c.Period, Coverage: "completa"}
	switch c.Source {
	case "ceis", "cnep", "pncp":
		day, err := time.Parse(time.DateOnly, c.Period)
		if err != nil {
			return nil, errors.New("competência diária deve ser AAAA-MM-DD")
		}
		if c.Source == "pncp" {
			if c.PageSize < 10 || c.PageSize > 500 || c.Pages < 0 {
				return nil, errors.New("PNCP requer tamanho de 10 a 500 e páginas >= 0")
			}
			c.meta.Origin = pageURL(day.Format("20060102"), 1, c.PageSize)
			c.meta.Scope = "Contratos e empenhos publicados no dia, fornecedor PJ"
			c.meta.Coverage = "parcial"
			return nil, nil
		}
		c.meta.Origin = "https://portaldatransparencia.gov.br/download-de-dados/" + c.Source + "/" + day.Format("20060102")
		c.meta.Scope = "Sanções de PJ no extrato diário " + strings.ToUpper(c.Source)
		return []batch{{c.Source, c.meta.Origin}}, nil
	case "pgfn_uniao", "pgfn_fgts":
		if !quarter.MatchString(c.Period) {
			return nil, errors.New("competência trimestral deve ser AAAA-Q1 a AAAA-Q4")
		}
		base := "https://dadosabertos.pgfn.gov.br/" + c.Period[:4] + "_trimestre_0" + c.Period[6:] + "/Dados_abertos_"
		sida := "Nao_Previdenciario"
		if c.Period >= "2026-Q3" {
			sida = "Sistema_SIDA"
		}
		all := []batch{{"sida", base + sida + ".zip"}, {"prev", base + "Previdenciario.zip"}}
		c.meta.Origin = pgfn
		c.meta.Scope = "Inscrições de PJ na União, SIDA e previdenciário"
		if c.Source == "pgfn_fgts" {
			all = []batch{{"fgts", base + "FGTS.zip"}}
			c.meta.Scope = "Inscrições de PJ no FGTS"
		} else if c.Batch != "" {
			switch c.Batch {
			case "sida":
				all = all[:1]
			case "prev":
				all = all[1:]
			default:
				return nil, errors.New("-lote deve ser sida ou prev")
			}
			c.meta.Scope = "Inscrições de PJ na União, somente " + strings.ToUpper(c.Batch)
			c.meta.Coverage = "parcial"
		} else if c.Input != "" {
			return nil, errors.New("informe -lote para arquivo local da União")
		}
		if len(all) == 1 {
			c.meta.Origin = all[0].url
		}
		return all, nil
	default:
		return nil, errors.New("fonte inválida")
	}
}

// Collect replaces the destination only after every selected input has been
// consumed. On a collection error the returned metadata can be sent separately.
func Collect(ctx context.Context, cfg Config) (Metadata, error) {
	c := collection{Config: cfg}
	if c.MaxMiB == 0 {
		c.MaxMiB = 32
	}
	if c.PageSize == 0 {
		c.PageSize = 10
	}
	if c.Client == nil {
		c.Client = &http.Client{Timeout: 45 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 4 || req.URL.Scheme != "https" || (req.URL.Host != via[0].URL.Host && req.URL.Host != "dadosabertos-download.cgu.gov.br") {
				return errors.New("redirecionamento inesperado")
			}
			return nil
		}}
	}
	batches, err := c.plan()
	if err != nil {
		return Metadata{}, err
	}
	if c.Input != "" {
		c.meta.Coverage = "parcial"
		c.meta.Scope += ", arquivo local de origem declarada"
	}
	c.meta.Collected = time.Now().UTC().Format(time.RFC3339)
	if err = c.write(ctx, batches); err != nil {
		c.meta.Coverage = "indisponivel"
		c.meta.Scope += ", coleta não concluída"
	}
	return c.meta, err
}

func (c *collection) write(ctx context.Context, batches []batch) error {
	dir := filepath.Dir(c.Output)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	out, err := os.CreateTemp(dir, ".complementos-*")
	if err != nil {
		return err
	}
	defer func() { out.Close(); os.Remove(out.Name()) }()
	w := bufio.NewWriterSize(out, 128<<10)
	// JSON whitespace reserves the first line for the final coverage report.
	const headerSize = 512
	if _, err = w.WriteString(strings.Repeat(" ", headerSize) + "\n"); err != nil {
		return err
	}
	c.encode = json.NewEncoder(w)
	if c.Source == "pncp" {
		if err = c.contracts(ctx); err != nil {
			return err
		}
	}
	for _, b := range batches {
		if err = c.readBatch(ctx, b); err != nil {
			return fmt.Errorf("%s: %w", b.kind, err)
		}
	}
	if c.skipped > 0 {
		c.meta.Coverage = "parcial"
		c.meta.Scope += fmt.Sprintf(", linhas sem vínculo seguro = %d", c.skipped)
	}
	if err = w.Flush(); err != nil {
		return err
	}
	header, err := json.Marshal(c.meta)
	if err != nil || len(header) > headerSize {
		return errors.New("metadados excedem limite")
	}
	if _, err = out.WriteAt(header, 0); err != nil {
		return err
	}
	if err = out.Sync(); err != nil {
		return err
	}
	if err = out.Close(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return os.Rename(out.Name(), c.Output)
}

func (c *collection) open(ctx context.Context, origin string, limit int64) (io.ReadCloser, error) {
	if c.Input != "" {
		return os.Open(c.Input)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.Client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == 204 && c.Source == "pncp" {
		resp.Body.Close()
		return nil, nil
	}
	if resp.StatusCode != 200 || resp.ContentLength > limit {
		resp.Body.Close()
		return nil, fmt.Errorf("HTTP %d ou arquivo acima do limite de %d bytes", resp.StatusCode, limit)
	}
	return resp.Body, nil
}
