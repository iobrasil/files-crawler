package complementos

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strings"
)

var pgfnMember = regexp.MustCompile(`(?i)^arquivo_lai_(sida|prev|fgts)_[^/]+_([0-9]{6})\.csv$`)

func (c *collection) matches(kind, name string) bool {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	if kind == "ceis" || kind == "cnep" {
		return strings.EqualFold(name, strings.ReplaceAll(c.Period, "-", "")+"_"+kind+".csv")
	}
	parts := pgfnMember.FindStringSubmatch(name)
	return len(parts) > 0 && strings.EqualFold(parts[1], kind) && parts[2] == fmt.Sprintf("%s%02d", c.Period[:4], (c.Period[6]-'0')*3)
}

// ZIP needs random access. Spool a single download to a private temporary
// file, then open each member independently without extracting its path.
func (c *collection) readBatch(ctx context.Context, b batch) error {
	limit := c.MaxMiB << 20
	var f *os.File
	var err error
	if c.Input != "" {
		f, err = os.Open(c.Input)
		if err != nil {
			return err
		}
	} else {
		body, err := c.open(ctx, b.url, limit)
		if err != nil {
			return err
		}
		defer body.Close()
		f, err = os.CreateTemp("", "iobrasil-*.zip")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		_, err = io.Copy(f, io.LimitReader(body, limit+1))
		if err != nil {
			f.Close()
			return err
		}
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() > limit {
		return errors.New("arquivo inválido ou acima de -max-mib")
	}
	if c.Input != "" && strings.EqualFold(path.Ext(c.Input), ".csv") {
		return c.readCSV(ctx, b, io.NewSectionReader(f, 0, st.Size()))
	}
	z, err := zip.NewReader(f, st.Size())
	if err != nil {
		return err
	}
	if len(z.File) == 0 || len(z.File) > 512 {
		return errors.New("quantidade de membros inválida")
	}
	remaining := uint64(32 << 30)
	found := false
	for _, item := range z.File {
		if item.FileInfo().IsDir() {
			continue
		}
		if !c.matches(b.kind, item.Name) || item.UncompressedSize64 > remaining {
			return errors.New("membro ZIP inesperado, competência divergente ou limite descompactado excedido")
		}
		remaining -= item.UncompressedSize64
		r, err := item.Open()
		if err != nil {
			return err
		}
		err = c.readCSV(ctx, b, r)
		closeErr := r.Close()
		if err != nil || closeErr != nil {
			return errors.Join(err, closeErr)
		}
		found = true
	}
	if !found {
		return errors.New("ZIP sem dados")
	}
	return nil
}
