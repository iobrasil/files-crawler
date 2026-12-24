package receita

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func tinyZIP(t *testing.T, name, data string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, data); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

const (
	root   = "/nc/public.php/dav/files/demo/"
	period = "2026-12"
	folder = root + period + "/"
)

type fixture struct {
	client *Client
	gets   atomic.Int32
	lists  atomic.Int32
	mode   atomic.Value
}

func serve(t *testing.T) *fixture {
	t.Helper()
	f := new(fixture)
	f.mode.Store("")
	good := tinyZIP(t, "dominio.csv", "teste")
	revised := tinyZIP(t, "dominio.csv", "outra")
	bad := bytes.Replace(good, []byte("teste"), []byte("outro"), 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mode := f.mode.Load().(string)
		if r.Header.Get("X-Requested-With") != "XMLHttpRequest" {
			t.Error("missing request header")
		}
		if r.Method == "GET" {
			n := f.gets.Add(1)
			name := path.Base(r.URL.Path)
			if r.URL.Path != folder+name {
				t.Errorf("unexpected GET %q", r.URL.Path)
			}
			if mode == "retry" && n == 1 {
				w.WriteHeader(503)
				return
			}
			tag := `"v1"`
			if mode == "changed" && (name == "Cnaes.zip" || name == "Empresas0.zip") {
				tag = `"v2"`
			}
			if r.Header.Get("If-Match") != tag {
				t.Errorf("wrong If-Match %q", r.Header.Get("If-Match"))
			}
			w.Header().Set("ETag", tag)
			if mode == "changed" && name == "Cnaes.zip" {
				w.Write(revised)
				return
			}
			if name == "Empresas0.zip" {
				switch mode {
				case "short":
					w.Write(good[:len(good)-1])
					return
				case "crc":
					w.Write(bad)
					return
				case "changed":
					w.WriteHeader(404)
					return
				case "extra":
					w.(http.Flusher).Flush()
					w.Write(good)
					w.Write([]byte{0})
					return
				case "etag":
					w.Header().Set("ETag", `"other"`)
				}
			}
			w.Write(good)
			return
		}
		if r.Method != "PROPFIND" || r.Header.Get("Depth") != "1" {
			t.Error("expected PROPFIND depth 1")
		}
		w.WriteHeader(207)
		fmt.Fprint(w, `<d:multistatus xmlns:d="DAV:">`)
		entry := func(href, props string) {
			fmt.Fprintf(w, `<d:response><d:href>%s</d:href><d:propstat><d:prop>%s</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`, href, props)
		}
		const collection = "<d:resourcetype><d:collection/></d:resourcetype>"
		entry(r.URL.Path, collection)
		switch r.URL.Path {
		case root:
			entry(folder, collection)
			entry(root+"2026-01/", collection)
			entry(root+"2026-13/", collection)
			entry(root+"cnpj.tar.gz", "")
		case folder:
			n := f.lists.Add(1)
			for name := range expectedInventory() {
				if mode == "missing" && name == "Socios9.zip" {
					continue
				}
				tag := "v1"
				if (mode == "drift" && n%2 == 0 && name == "Simples.zip") || (mode == "changed" && name == "Cnaes.zip") {
					tag = "v2"
				}
				if mode == "changed" && name == "Empresas0.zip" {
					tag = "v2"
				}
				entry(folder+name, fmt.Sprintf("<d:getcontentlength>%d</d:getcontentlength><d:getetag>&quot;%s&quot;</d:getetag>", len(good), tag))
			}
			switch mode {
			case "new":
				entry(folder+"Novo.zip", "")
			case "foreign":
				entry("https://outro.example"+folder+"Cnaes.zip", "")
			case "duplicate":
				entry(folder+"Cnaes.zip", "")
			case "escape":
				entry(folder+"..%2fmal.zip", "")
			}
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		fmt.Fprint(w, "</d:multistatus>")
	}))
	t.Cleanup(server.Close)
	cfg := DefaultConfig()
	cfg.Origin = server.URL + "/nc/index.php/s/demo"
	cfg.Attempts = 1
	var err error
	f.client, err = New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func read(t *testing.T, filename string) []byte {
	t.Helper()
	b, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCollect(t *testing.T) {
	ctx := context.Background()
	f := serve(t)
	periods, err := f.client.Periods(ctx)
	if err != nil || !slices.Equal(periods, []string{"2026-01", period}) {
		t.Fatal(periods, err)
	}
	dir := t.TempDir()
	m, err := f.client.Collect(ctx, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Files) != 37 || m.Observed.IsZero() || m.Period != period || m.Origin != f.client.config.Origin {
		t.Fatalf("unexpected manifest: %+v", m)
	}
	latest := filepath.Join(dir, "latest.json")
	raw := read(t, latest)
	if !bytes.Equal(raw, read(t, filepath.Join(dir, period, "manifesto.json"))) {
		t.Fatal("different manifests")
	}
	var published Manifest
	if err := json.Unmarshal(raw, &published); err != nil || !reflect.DeepEqual(m, published) {
		t.Fatal("invalid manifest", err)
	}
	counts := map[string]int{}
	for _, a := range m.Files {
		counts[a.Kind]++
		data := read(t, filepath.Join(dir, filepath.FromSlash(a.Path)))
		if !filepath.IsLocal(a.Path) || path.Base(a.Path) != a.Name || fmt.Sprintf("%x", sha256.Sum256(data)) != a.SHA256 || int64(len(data)) != a.Size {
			t.Fatal(a)
		}
	}
	if !reflect.DeepEqual(counts, map[string]int{"empresas": 10, "estabelecimentos": 10, "socios": 10, "simples": 1, "cnaes": 1, "municipios": 1, "naturezas": 1, "qualificacoes": 1, "motivos": 1, "paises": 1}) {
		t.Fatal(counts)
	}
	again, err := f.client.Collect(ctx, dir, period)
	if err != nil || !slices.Equal(m.Files, again.Files) || f.gets.Load() != 37 {
		t.Fatal("duplicate download", err, f.gets.Load())
	}
	// Same-size damage to a local file must be detected by SHA-256.
	local := filepath.Join(dir, m.Files[0].Path)
	if err := os.WriteFile(local, make([]byte, m.Files[0].Size), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.client.Collect(ctx, dir, period); err != nil || f.gets.Load() != 38 {
		t.Fatal("cache repair", err, f.gets.Load())
	}
	if fmt.Sprintf("%x", sha256.Sum256(read(t, local))) != m.Files[0].SHA256 {
		t.Fatal("failed to restore file")
	}
	f.client.config.Force = true
	if _, err := f.client.Collect(ctx, dir, period); err != nil || f.gets.Load() != 75 {
		t.Fatal("force", err, f.gets.Load())
	}
	objects, err := filepath.Glob(filepath.Join(dir, period, "*", "*.zip"))
	if err != nil || len(objects) != 37 {
		t.Fatal("duplicate files", err, len(objects))
	}
}

func TestFailureKeepsLastManifest(t *testing.T) {
	for mode, want := range map[string]string{
		"missing": "ausente Socios9.zip", "new": "inesperado", "foreign": "fora da origem", "duplicate": "duplicado", "escape": "inválido",
		"short": "truncado", "crc": "checksum", "drift": "inventário mudou", "extra": "excede", "etag": "ETag",
		"fileLimit": "limite", "totalLimit": "limite", "expandedLimit": "descompactado",
	} {
		t.Run(mode, func(t *testing.T) {
			f := serve(t)
			f.mode.Store(mode)
			switch mode {
			case "fileLimit":
				f.client.config.MaxFile = 1
			case "totalLimit":
				f.client.config.MaxTotal = 500
			case "expandedLimit":
				f.client.config.MaxExpanded = 1
			}
			dir := t.TempDir()
			latest := filepath.Join(dir, "latest.json")
			const original = `{"competencia":"2026-11"}`
			if err := os.WriteFile(latest, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
			_, err := f.client.Collect(context.Background(), dir, period)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("expected %s, got %v", want, err)
			}
			if string(read(t, latest)) != original {
				t.Fatal("latest was replaced")
			}
			files, _ := filepath.Glob(filepath.Join(dir, period, ".baixando-*"))
			if len(files) != 0 {
				t.Fatal(files)
			}
		})
	}
}

func TestResume(t *testing.T) {
	f := serve(t)
	dir := t.TempDir()
	f.mode.Store("short")
	if _, err := f.client.Collect(context.Background(), dir, period); err == nil || f.gets.Load() != 2 {
		t.Fatal(err)
	}
	f.mode.Store("")
	if _, err := f.client.Collect(context.Background(), dir, period); err != nil || f.gets.Load() != 38 {
		t.Fatal(err, f.gets.Load())
	}
}

func TestRetry(t *testing.T) {
	f := serve(t)
	f.mode.Store("retry")
	f.client.config.Attempts = 2
	if _, err := f.client.Collect(context.Background(), t.TempDir(), period); err != nil || f.gets.Load() != 38 {
		t.Fatal(err, f.gets.Load())
	}
}

func TestFailedRevisionPreservesPublishedFiles(t *testing.T) {
	f := serve(t)
	dir := t.TempDir()
	ctx := context.Background()
	first, err := f.client.Collect(ctx, dir, period)
	if err != nil {
		t.Fatal(err)
	}
	latest := filepath.Join(dir, "latest.json")
	raw := read(t, latest)
	original := filepath.Join(dir, first.Files[0].Path)
	data := read(t, original)
	f.mode.Store("changed")
	_, err = f.client.Collect(ctx, dir, period)
	if err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, read(t, latest)) || !bytes.Equal(data, read(t, original)) {
		t.Fatal("partial revision broke previous snapshot")
	}
}
