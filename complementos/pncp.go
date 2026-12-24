package complementos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

func pageURL(day string, page, size int) string {
	return fmt.Sprintf("%s?dataInicial=%s&dataFinal=%s&pagina=%d&tamanhoPagina=%d", pncp, day, day, page, size)
}

type page struct {
	Number  int `json:"numeroPagina"`
	Total   int `json:"totalPaginas"`
	Records int `json:"totalRegistros"`
	Data    []struct {
		Kind      string `json:"tipoPessoa"`
		Supplier  string `json:"niFornecedor"`
		Reference string `json:"numeroControlePNCP"`
		Published string `json:"dataPublicacaoPncp"`
	} `json:"data"`
}

// Decode one bounded page at a time. No issuer, subcontractor, name or
// contract text is part of the supplier projection.
func (c *collection) readPage(ctx context.Context, origin string) (*page, error) {
	limit := min(c.MaxMiB<<20, 8<<20)
	body, err := c.open(ctx, origin, limit)
	if err != nil || body == nil {
		return nil, err
	}
	defer body.Close()
	r := &io.LimitedReader{R: body, N: limit + 1}
	d := json.NewDecoder(r)
	var p page
	if d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF || r.N == 0 || p.Data == nil {
		return nil, errors.New("página PNCP inválida ou acima do limite")
	}
	return &p, nil
}

var contractID = regexp.MustCompile(`^[0-9A-Z]{12}[0-9]{2}-2-[0-9]{1,10}/[0-9]{4}$`)

func (c *collection) contracts(ctx context.Context) error {
	day := strings.ReplaceAll(c.Period, "-", "")
	var total, records int
	for n := 1; ; n++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		u := pageURL(day, n, c.PageSize)
		p, err := c.readPage(ctx, u)
		if err != nil {
			return fmt.Errorf("página %d: %w", n, err)
		}
		if n == 1 && (p == nil || (p.Total == 0 && p.Records == 0 && len(p.Data) == 0)) {
			c.meta.Scope += ", sem resultados no dia"
			return nil
		}
		if p == nil || p.Number != n || p.Total < n || p.Total > 1000000 || len(p.Data) == 0 || len(p.Data) > c.PageSize {
			return fmt.Errorf("paginação inválida na página %d", n)
		}
		if n == 1 {
			total, records = p.Total, p.Records
		}
		if total != p.Total || records != p.Records || records < 1 || (records-1)/c.PageSize+1 != total || len(p.Data) != min(c.PageSize, records-(n-1)*c.PageSize) {
			return errors.New("contagem inconsistente ou alterada durante paginação")
		}
		for _, r := range p.Data {
			if !strings.HasPrefix(r.Published, c.Period) {
				return errors.New("data de publicação divergente")
			}
			if r.Kind == "PF" {
				continue
			}
			if r.Kind != "PJ" || !contractID.MatchString(r.Reference) {
				c.skipped++
				continue
			}
			if err = c.emit(Record{CNPJ: corporateID(r.Supplier), Reference: r.Reference, Status: "Publicado", URL: u}); err != nil {
				return err
			}
		}
		if c.Input != "" || n == total || n == c.Pages {
			c.meta.Scope += fmt.Sprintf(", %d de %d páginas de até %d registros", n, total, c.PageSize)
			return nil
		}
		select {
		case <-time.After(300 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
