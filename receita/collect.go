package receita

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type checkedReader struct {
	ctx context.Context
	r   io.Reader
}

func (r checkedReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func checkMembers(archive *zip.Reader, limit int64) error {
	if len(archive.File) == 0 || len(archive.File) > 1000 {
		return errors.New("quantidade inválida de entradas")
	}
	for _, member := range archive.File {
		if !member.Mode().IsRegular() || !fs.ValidPath(member.Name) || strings.ContainsAny(member.Name, "\\:") {
			return errors.New("entrada inválida no ZIP")
		}
		if member.UncompressedSize64 == 0 || member.UncompressedSize64 > uint64(limit) {
			return errors.New("entrada vazia ou limite descompactado excedido")
		}
		limit -= int64(member.UncompressedSize64)
	}
	return nil
}

// Read through EOF for every member to check deflate, sizes and CRC. Never
// extract remote names onto the filesystem or buffer entire members in RAM.
func validateZIP(ctx context.Context, filename string, limit int64) error {
	archive, err := zip.OpenReader(filename)
	if err != nil {
		return err
	}
	defer archive.Close()
	if err := checkMembers(&archive.Reader, limit); err != nil {
		return err
	}
	for _, member := range archive.File {
		r, err := member.Open()
		if err != nil {
			return err
		}
		crc := crc32.NewIEEE()
		n, err := io.Copy(crc, checkedReader{ctx, r})
		closeErr := r.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if n != int64(member.UncompressedSize64) || crc.Sum32() != member.CRC32 {
			return zip.ErrChecksum
		}
	}
	return nil
}

func filePath(period string, f File) string {
	return path.Join(period, f.SHA256, f.Name)
}

func (c *Client) download(ctx context.Context, out, period string, f File) (File, error) {
	err := c.request(ctx, http.MethodGet, f.URL, f.ETag, func(res *http.Response) error {
		if etag := res.Header.Get("ETag"); etag != "" && f.ETag != "" && etag != f.ETag {
			return errors.New("ETag alterado durante o download")
		}
		if res.ContentLength >= 0 && res.ContentLength != f.Size {
			return fmt.Errorf("arquivo truncado ou alterado: %d de %d bytes", res.ContentLength, f.Size)
		}
		tmp, err := os.CreateTemp(filepath.Join(out, period), ".baixando-*")
		if err != nil {
			return err
		}
		defer os.Remove(tmp.Name())
		defer tmp.Close()
		digest := sha256.New()
		n, err := io.CopyN(io.MultiWriter(tmp, digest), res.Body, f.Size)
		if err != nil {
			var local *os.PathError
			if errors.As(err, &local) {
				return err
			}
			return fmt.Errorf("%w: arquivo truncado (%d de %d bytes): %w", errRead, n, f.Size, err)
		}
		var extra [1]byte
		if n, err := io.ReadFull(res.Body, extra[:]); n != 0 || err != io.EOF {
			return fmt.Errorf("%w: resposta excede o tamanho ou não foi concluída", errRead)
		}
		if err := tmp.Sync(); err != nil {
			return err
		}
		if err := tmp.Close(); err != nil {
			return err
		}
		if err := validateZIP(ctx, tmp.Name(), c.config.MaxExpanded); err != nil {
			return fmt.Errorf("ZIP inválido: %w", err)
		}
		f.SHA256 = hex.EncodeToString(digest.Sum(nil))
		f.Path = filePath(period, f)
		dest := filepath.Join(out, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			return err
		}
		return os.Rename(tmp.Name(), dest)
	})
	return f, err
}

// Only trust a locally verified object when the current remote validator
// still matches. Construct paths from the known inventory and digest.
func (c *Client) reusable(ctx context.Context, out, period string, current, cached File) bool {
	if !strongETag(current.ETag) || cached.ETag != current.ETag || cached.Size != current.Size ||
		cached.URL != current.URL || cached.Name != current.Name || len(cached.SHA256) != 64 {
		return false
	}
	if _, err := hex.DecodeString(cached.SHA256); err != nil {
		return false
	}
	src, err := os.Open(filepath.Join(out, filepath.FromSlash(filePath(period, cached))))
	if err != nil {
		return false
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != current.Size {
		return false
	}
	archive, err := zip.NewReader(src, info.Size())
	if err != nil || checkMembers(archive, c.config.MaxExpanded) != nil {
		return false
	}
	h := sha256.New()
	_, err = io.Copy(h, checkedReader{ctx, src})
	return err == nil && hex.EncodeToString(h.Sum(nil)) == cached.SHA256
}

func writeJSON(filename string, value any) error {
	tmp, err := os.CreateTemp(filepath.Dir(filename), ".manifesto-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	encoder := json.NewEncoder(tmp)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filename)
}

// Collect checkpoints completed files and publishes latest.json only after a
// second listing confirms that the snapshot remained stable.
func (c *Client) Collect(ctx context.Context, out, period string) (Manifest, error) {
	if out == "" {
		return Manifest{}, errors.New("diretório de saída obrigatório")
	}
	m, err := c.List(ctx, period)
	if err != nil {
		return Manifest{}, err
	}
	dir := filepath.Join(out, m.Period)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return Manifest{}, err
	}
	progress := filepath.Join(dir, ".progresso.json")
	cache := map[string]File{}
	if !c.config.Force {
		raw, err := os.ReadFile(progress)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return Manifest{}, err
		}
		if err == nil {
			if err := json.Unmarshal(raw, &cache); err != nil || cache == nil {
				return Manifest{}, errors.New("progresso inválido, use -forcar")
			}
		}
	}
	inventory := append([]File(nil), m.Files...)
	for i, f := range inventory {
		if ctx.Err() != nil {
			return Manifest{}, ctx.Err()
		}
		cached := cache[f.Name]
		if c.reusable(ctx, out, m.Period, f, cached) {
			m.Files[i].SHA256 = cached.SHA256
			m.Files[i].Path = filePath(m.Period, cached)
			continue
		}
		complete, err := c.download(ctx, out, m.Period, f)
		if err != nil {
			return Manifest{}, fmt.Errorf("%s: %w", f.Name, err)
		}
		m.Files[i] = complete
		cache[f.Name] = complete
		if err := writeJSON(progress, cache); err != nil {
			return Manifest{}, err
		}
	}
	again, err := c.List(ctx, m.Period)
	if err != nil {
		return Manifest{}, err
	}
	for i, f := range inventory {
		if again.Files[i] != f {
			return Manifest{}, fmt.Errorf("inventário mudou durante a coleta: %s", f.Name)
		}
	}
	if err := ctx.Err(); err != nil {
		return Manifest{}, err
	}
	if err := writeJSON(filepath.Join(dir, "manifesto.json"), m); err != nil {
		return Manifest{}, err
	}
	if err := writeJSON(filepath.Join(out, "latest.json"), m); err != nil {
		return Manifest{}, err
	}
	return m, nil
}
