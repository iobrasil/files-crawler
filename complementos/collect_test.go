package complementos

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const cguHeader = "CADASTRO;CÓDIGO DA SANÇÃO;TIPO DE PESSOA;CPF OU CNPJ DO SANCIONADO;NOME DO SANCIONADO;CATEGORIA DA SANÇÃO\r\n"
const debtHeader = "TIPO_PESSOA;CPF_CNPJ;NUMERO_INSCRICAO;TIPO_SITUACAO_INSCRICAO;SITUACAO_INSCRICAO;TIPO_DEVEDOR\n"

func archive(t *testing.T, files map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, body := range files {
		dst, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(dst, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func client(fn func(*http.Request) (int, string)) *http.Client {
	return &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		status, body := fn(r)
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), ContentLength: -1}, nil
	})}
}

func run(t *testing.T, c Config, coverage string) []Record {
	t.Helper()
	m, err := Collect(context.Background(), c)
	if err != nil || m.Coverage != coverage {
		t.Fatalf("%+v %v", m, err)
	}
	data, err := os.ReadFile(c.Output)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "CONFIDENCIAL") || strings.Contains(string(data), "***") {
		t.Fatal("vazamento de dados")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	var got Metadata
	if err = d.Decode(&got); err != nil || got != m || got.Source != c.Source || got.Period != c.Period || !strings.HasPrefix(got.Origin, "https://") {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err = time.Parse(time.RFC3339, m.Collected); err != nil {
		t.Fatal(err)
	}
	var rows []Record
	for {
		var r Record
		err = d.Decode(&r)
		if err == io.EOF {
			break
		}
		if err != nil || r.Reference == "" || r.Status == "" || r.URL == "" {
			t.Fatalf("%+v %v", r, err)
		}
		rows = append(rows, r)
	}
	return rows
}

func TestCNPJFormats(t *testing.T) {
	for _, id := range []string{"12abc34501de35", "12.ABC.345/01DE-35", "12.ABC.345/01DE35"} {
		if got := corporateID(id); got != "12ABC34501DE35" {
			t.Errorf("formato %q retornou %q", id, got)
		}
	}
	for _, id := range []string{"00000000000000", "12.ABC.345/01DE36", "12.ABC.345/01DE/35", "12ABC34?01DE35", "12345678"} {
		if corporateID(id) != "" {
			t.Errorf("aceitou %q", id)
		}
	}
}

func TestCGU(t *testing.T) {
	for _, src := range []string{"ceis", "cnep"} {
		code := strings.ToUpper(src)
		csv := cguHeader + code + ";100;J;00.000.000/0001-91;\"CONFIDENCIAL;\nlinha\";Suspensão\n" + code + ";101;F;00000000000191;CONFIDENCIAL;Multa\n"
		// Simulate the Latin-1 files served by the portal.
		var b bytes.Buffer
		for _, r := range csv {
			b.WriteByte(byte(r))
		}
		body := archive(t, map[string]string{"20261223_" + code + ".csv": b.String()})
		cfg := Config{Source: src, Period: "2026-12-23", Output: filepath.Join(t.TempDir(), "out.jsonl"), Client: client(func(r *http.Request) (int, string) {
			if r.URL.Path != "/download-de-dados/"+src+"/20261223" {
				t.Fatal(r.URL)
			}
			return 200, body
		})}
		for range 2 {
			rows := run(t, cfg, "completa")
			if len(rows) != 1 || rows[0].CNPJ != "00000000000191" || rows[0].Reference != "100" || rows[0].Status != "Suspensão" {
				t.Fatal(rows)
			}
		}
		body = archive(t, map[string]string{"20261223_" + code + ".csv": cguHeader + code + ";102;F;***.111.111-**;CONFIDENCIAL;Multa\n"})
		if len(run(t, cfg, "completa")) != 0 {
			t.Fatal("deveria estar vazio")
		}
	}
}

func TestLocalMasksAndTypes(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{Source: "ceis", Period: "2026-12-23", Input: filepath.Join(dir, "data.csv"), Output: filepath.Join(dir, "out.jsonl")}
	str := "\ufeff" + cguHeader + "CEIS;1;J;***.111.111-**;CONFIDENCIAL;Multa\nCEIS;2;J;00000000000192;;Multa\nCEIS;3;J;12.abc.345/01de-35;;Multa\nCEIS;4;;00000000000191;;Multa\n"
	if err := os.WriteFile(cfg.Input, []byte(str), 0600); err != nil {
		t.Fatal(err)
	}
	rows := run(t, cfg, "parcial")
	if len(rows) != 1 || rows[0].CNPJ != "12ABC34501DE35" {
		t.Fatal(rows)
	}
}

func TestPGFN(t *testing.T) {
	for _, src := range []string{"pgfn_uniao", "pgfn_fgts"} {
		cfg := Config{Source: src, Period: "2026-Q3", Output: filepath.Join(t.TempDir(), "out.jsonl"), Client: client(func(r *http.Request) (int, string) {
			kind := "FGTS"
			if strings.Contains(r.URL.Path, "Sistema_SIDA") {
				kind = "SIDA"
			} else if strings.Contains(r.URL.Path, "Previdenciario") {
				kind = "PREV"
			}
			csv := debtHeader + "Pessoa jurídica;00.000.000/0001-91;0000123456789;Suspenso por decisão judicial;SUSPENSA;Principal\nPessoa jurídica;00000000000191;000000001;Garantia;GARANTIDA;CORRESPONSAVEL\nPessoa jurídica;00000000000191;000000002;Benefício Fiscal;ATIVA AJUIZADA NEGOCIADA NO SISPAR;SOLIDARIO\nPessoa física;***.111.111-**;000000002;Em cobrança;ATIVA;Principal\n"
			if kind == "FGTS" {
				csv = strings.Replace(csv, "0000123456789", "CSBA000000001", 1)
			}
			return 200, archive(t, map[string]string{"arquivo_lai_" + kind + "_1_202609.csv": csv, "arquivo_lai_" + kind + "_NA_202609.csv": debtHeader})
		})}
		rows := run(t, cfg, "completa")
		want := 3
		if src == "pgfn_uniao" {
			want = 6
		}
		if len(rows) != want || !strings.Contains(rows[0].Status, "Suspenso") || !strings.Contains(rows[1].Status, "Garantia") || !strings.Contains(rows[2].Status, "NEGOCIADA") || !strings.Contains(rows[1].Reference, "CORRESPONSAVEL") {
			t.Fatal(rows)
		}
		if src == "pgfn_uniao" {
			if rows[0].Reference == rows[3].Reference {
				t.Fatal("colisão entre lotes")
			}
			cfg.Batch = "prev"
			if len(run(t, cfg, "parcial")) != 3 {
				t.Fatal("subconjunto incorreto")
			}
		}
	}
}

func TestPreserveLastGood(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.jsonl")
	if err := os.WriteFile(path, []byte("anterior"), 0600); err != nil {
		t.Fatal(err)
	}
	for i, body := range []string{
		"", "bad zip", strings.Repeat("z", 1<<20+1),
		archive(t, map[string]string{"20261222_CEIS.csv": cguHeader}),
		archive(t, map[string]string{"20261223_CEIS.csv": "nova;coluna\n"}),
		archive(t, map[string]string{"20261223_CEIS.csv": cguHeader + "CEIS;1;J;00000000000191;;Multa\nruim\n"}),
		archive(t, map[string]string{"20261223_CEIS.csv": cguHeader + "CEIS;1;J;00000000000191;" + strings.Repeat("x", 1<<20) + ";Multa\n"}),
	} {
		cfg := Config{Source: "ceis", Period: "2026-12-23", Output: path, MaxMiB: 1, Client: client(func(r *http.Request) (int, string) {
			if i == 0 {
				return 503, ""
			}
			return 200, body
		})}
		m, err := Collect(context.Background(), cfg)
		data, _ := os.ReadFile(path)
		entries, _ := os.ReadDir(dir)
		if err == nil || m.Coverage != "indisponivel" || string(data) != "anterior" || len(entries) != 1 {
			t.Fatalf("caso %d: %+v %v", i, m, err)
		}
	}
}

func TestPNCP(t *testing.T) {
	cfg := Config{Source: "pncp", Period: "2026-07-01", Output: filepath.Join(t.TempDir(), "out.jsonl"), Pages: 1}
	const row = `{"dataPublicacaoPncp":"2026-07-01T12:30:00","tipoPessoa":"PJ","niFornecedor":"12ABC34501DE35","orgaoEntidade":{"cnpj":"00000000000191"},"nomeRazaoSocialFornecedor":"CONFIDENCIAL","numeroControlePNCP":"00000000000191-2-000001/2026"}`
	first := row + "," + strings.Replace(row, "PJ", "PF", 1) + "," + strings.Replace(row, "12ABC34501DE35", "", 1) + strings.Repeat(","+strings.Replace(row, "PJ", "PF", 1), 7)
	calls := 0
	cfg.Client = client(func(r *http.Request) (int, string) {
		calls++
		n := r.URL.Query().Get("pagina")
		data := first
		if n == "2" {
			data = strings.Replace(row, "-000001/", "-000002/", 1)
		}
		return 200, fmt.Sprintf(`{"numeroPagina":%s,"totalPaginas":2,"totalRegistros":11,"data":[%s]}`, n, data)
	})
	rows := run(t, cfg, "parcial")
	if calls != 1 || len(rows) != 1 || rows[0].CNPJ != "12ABC34501DE35" {
		t.Fatal(rows)
	}
	cfg.Pages = 0
	rows = run(t, cfg, "parcial")
	if calls != 3 || len(rows) != 2 || rows[0].Reference == rows[1].Reference {
		t.Fatal(rows)
	}
	cfg.Client = client(func(*http.Request) (int, string) { return 204, "" })
	if len(run(t, cfg, "parcial")) != 0 {
		t.Fatal("204 inesperado")
	}
	cfg.Client = client(func(*http.Request) (int, string) { return 200, `{"data":null}` })
	if _, err := Collect(context.Background(), cfg); err == nil {
		t.Fatal("página inválida aceita")
	}
}
