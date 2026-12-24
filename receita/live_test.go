package receita

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Explicit opt-in. Hard limits keep this probe independent of a full run.
func TestOfficialDomain(t *testing.T) {
	if os.Getenv("RECEITA_TESTE_REAL") != "1" {
		t.Skip("defina RECEITA_TESTE_REAL=1 para consultar a origem pública")
	}
	const period = "2026-12"
	cfg := DefaultConfig()
	cfg.Attempts = 1
	cfg.Timeout = 45 * time.Second
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	months, err := c.Periods(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(months, period) {
		t.Fatalf("%s ausente em %v", period, months)
	}
	m, err := c.List(ctx, period)
	if err != nil {
		t.Fatal(err)
	}
	var total int64
	var sample File
	for _, f := range m.Files {
		total += f.Size
		if f.Name == "Qualificacoes.zip" {
			sample = f
		}
	}
	t.Logf("%d competências (%s a %s), %s com %d ZIPs e %d bytes", len(months), months[0], months[len(months)-1], period, len(m.Files), total)
	if sample.Size <= 0 || sample.Size > 64<<10 {
		t.Fatalf("amostra fora do limite: %d", sample.Size)
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, period), 0700); err != nil {
		t.Fatal(err)
	}
	cfg.MaxExpanded = 1 << 20
	c.config = cfg
	file, err := c.download(ctx, dir, period, sample)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s: tamanho=%d sha256=%s", file.URL, file.Size, file.SHA256)
}
