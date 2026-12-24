package complementos

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Validate both Receita check digits. Never pad short documents, expand
// masks, look up names or infer an establishment from its root.
func corporateID(raw string) string {
	id := strings.TrimSpace(raw)
	if (len(id) == 17 || len(id) == 18) && id[2] == '.' && id[6] == '.' && id[10] == '/' && (len(id) == 17 || id[15] == '-') {
		id = id[:2] + id[3:6] + id[7:10] + id[11:15] + id[len(id)-2:]
	}
	if len(id) != 14 || id == "00000000000000" {
		return ""
	}
	for i := 0; i < 12; i++ {
		ch := id[i]
		if !(ch >= '0' && ch <= '9' || ch >= 'A' && ch <= 'Z' || ch >= 'a' && ch <= 'z') {
			return ""
		}
	}
	id = strings.ToUpper(id)
	for n := 12; n < 14; n++ {
		sum := 0
		for i := 0; i < n; i++ {
			sum += int(id[i]-'0') * (2 + (n-i-1)%8)
		}
		digit := (11 - sum%11) % 11
		if digit == 10 {
			digit = 0
		}
		if id[n] != byte('0'+digit) {
			return ""
		}
	}
	return id
}

func decode(s string) string {
	s = strings.TrimSpace(s)
	if utf8.ValidString(s) {
		return s
	}
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		out.WriteRune(rune(s[i]))
	}
	return out.String()
}

var accents = strings.NewReplacer("Ã", "A", "Á", "A", "Â", "A", "Ç", "C", "É", "E", "Ê", "E", "Í", "I", "Ó", "O", "Õ", "O", "Ú", "U")

func key(s string) string { return accents.Replace(strings.ToUpper(decode(s))) }

func label(s string) bool {
	if len(s) == 0 || len(s) > 256 {
		return false
	}
	digits := 0
	for _, r := range s {
		if unicode.IsDigit(r) {
			digits++
		}
		if unicode.IsControl(r) || r == '@' || r == '*' || digits > 8 {
			return false
		}
	}
	return true
}

func (c *collection) emit(r Record) error {
	if r.CNPJ == "" || r.Reference == "" || !label(r.Status) {
		c.skipped++
		return nil
	}
	return c.encode.Encode(r)
}

var sanctionCode = regexp.MustCompile(`^[0-9]{1,10}$`)

// SIDA and PREV use numeric identifiers. FGTS also carries prefixes such
// as CS + UF. Do not pass an isolated 11-digit identifier to screening.
var inscription = regexp.MustCompile(`^([0-9]{1,10}|[0-9]{12,20})$`)
var fgtsInscription = regexp.MustCompile(`^[A-Z]{2,4}[0-9]{8,10}$`)

func (c *collection) readCSV(ctx context.Context, b batch, in io.Reader) error {
	// Reset a per-record budget, including multiline fields and reader lookahead.
	const maxRecord = 1 << 20
	limit := &io.LimitedReader{R: in, N: maxRecord}
	r := csv.NewReader(limit)
	r.Comma = ';'
	r.ReuseRecord = true
	header, err := r.Read()
	if err != nil || limit.N == 0 {
		return errors.New("cabeçalho CSV inválido")
	}
	columns := map[string]int{}
	for i, h := range header {
		name := key(strings.TrimPrefix(h, "\ufeff"))
		if _, ok := columns[name]; ok {
			return errors.New("coluna duplicada")
		}
		columns[name] = i
	}
	cgu := b.kind == "ceis" || b.kind == "cnep"
	required := []string{"TIPO_PESSOA", "CPF_CNPJ", "NUMERO_INSCRICAO", "TIPO_SITUACAO_INSCRICAO", "SITUACAO_INSCRICAO", "TIPO_DEVEDOR"}
	if cgu {
		required = []string{"TIPO DE PESSOA", "CPF OU CNPJ DO SANCIONADO", "CODIGO DA SANCAO", "CATEGORIA DA SANCAO", "CADASTRO"}
	}
	for _, col := range required {
		if _, ok := columns[col]; !ok {
			return fmt.Errorf("falta coluna %s", col)
		}
	}
	for n := 2; ; n++ {
		if err = ctx.Err(); err != nil {
			return err
		}
		// Read may consume bytes already buffered by encoding/csv. Measure
		// actual record size independently of the cap on underlying reads.
		start := r.InputOffset()
		limit.N = maxRecord + 1
		row, err := r.Read()
		if limit.N == 0 || r.InputOffset()-start > maxRecord {
			return fmt.Errorf("registro %d acima de 1 MiB", n)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("registro CSV %d: %w", n, err)
		}
		value := func(i int) string { return decode(row[columns[required[i]]]) }
		if cgu && !strings.EqualFold(value(4), b.kind) {
			return fmt.Errorf("cadastro divergente no registro %d", n)
		}
		switch key(value(0)) {
		case "F", "PF", "PESSOA FISICA", "FISICA":
			continue
		case "J", "PJ", "PESSOA JURIDICA", "JURIDICA":
		default:
			c.skipped++
			continue
		}
		id := corporateID(value(1))
		if id == "" {
			c.skipped++
			continue
		}
		ref, status := value(2), value(3)
		if cgu {
			if !sanctionCode.MatchString(ref) {
				c.skipped++
				continue
			}
		} else {
			role := key(value(5))
			validRef := inscription.MatchString(ref) || (b.kind == "fgts" && fgtsInscription.MatchString(ref))
			if !validRef || (role != "PRINCIPAL" && role != "CORRESPONSAVEL" && role != "SOLIDARIO") {
				c.skipped++
				continue
			}
			ref = strings.ToUpper(b.kind) + "-" + ref + "-" + role
			if detail := value(4); detail != "" && status != "" && detail != status {
				status += " | " + detail
			}
		}
		if err = c.emit(Record{CNPJ: id, Reference: ref, Status: status, URL: b.url}); err != nil {
			return err
		}
	}
}
