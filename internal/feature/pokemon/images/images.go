// Package images caches Pokémon artwork on disk (docs/design.md §5.3): it
// downloads the official artwork, writes it with a 256 px thumbnail
// atomically, and records the result in pokemon.image_status.
package images

// Tải ảnh gốc về đĩa VPS và tạo thumbnail 256 px. Trên VPS, Go chỉ GHI ảnh; Caddy đọc file và trả cho app.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	_ "embed" // placeholder.png

	"golang.org/x/image/draw"
)

// Statuses stored in pokemon.image_status.
const (
	StatusPending = "pending"
	StatusCached  = "cached"
	StatusMissing = "missing"
)

// ThumbSize is the longest side of thumbnails in pixels.
const ThumbSize = 256

// DefaultSourceBaseURL is the official-artwork directory of the PokeAPI sprites repo.
const DefaultSourceBaseURL = "https://raw.githubusercontent.com/PokeAPI/sprites/master/sprites/pokemon/other/official-artwork"

// maxImageBytes bounds one download (artwork is ~100-300 KB).
const maxImageBytes = 8 << 20

// ErrNotFound means the source has no image for the id (HTTP 404).
var ErrNotFound = errors.New("images: not found at source")

//go:embed placeholder.png
var placeholderPNG []byte

// Source downloads the artwork PNG of a Pokémon.
type Source interface {
	Fetch(ctx context.Context, id int64) ([]byte, error)
}

// HTTPSource is the real Source.
type HTTPSource struct {
	Client  *http.Client // default: 20 s timeout
	BaseURL string       // default DefaultSourceBaseURL, no trailing slash
	UA      string
}

// Fetch downloads {BaseURL}/{id}.png. 404 is ErrNotFound; anything else that
// is not a 200 is a plain (retryable) error.
func (s HTTPSource) Fetch(ctx context.Context, id int64) ([]byte, error) {
	c := s.Client
	if c == nil {
		c = &http.Client{Timeout: 20 * time.Second}
	}
	base := s.BaseURL
	if base == "" {
		base = DefaultSourceBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/"+strconv.FormatInt(id, 10)+".png", nil)
	if err != nil {
		return nil, err
	}
	if s.UA != "" {
		req.Header.Set("User-Agent", s.UA)
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download image %d: %w", id, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, ErrNotFound
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("download image %d: HTTP %d", id, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes))
	if err != nil {
		return nil, fmt.Errorf("download image %d: %w", id, err)
	}
	return body, nil
}

// Thumbnail decodes a PNG and scales it down to fit ThumbSize x ThumbSize
// (aspect ratio kept, never enlarged) with Catmull-Rom, returning PNG bytes.
func Thumbnail(src []byte) ([]byte, error) {
	img, err := png.Decode(bytes.NewReader(src))
	if err != nil {
		return nil, fmt.Errorf("decode png: %w", err)
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 {
		return nil, errors.New("empty image")
	}
	if w > ThumbSize || h > ThumbSize {
		if w >= h {
			h = max(1, h*ThumbSize/w)
			w = ThumbSize
		} else {
			w = max(1, w*ThumbSize/h)
			h = ThumbSize
		}
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Over, nil)
	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil {
		return nil, fmt.Errorf("encode thumbnail: %w", err)
	}
	return out.Bytes(), nil
}

// Store writes files under Dir: artwork/{id}.png, thumb/{id}.png, placeholder.png,
// quiz/{random}.png (quiz silhouettes) and cards/{random}.png (reward cards).
// Files are 0644 and directories 0755 so the web server (Caddy) can read them.
type Store struct{ Dir string }

// EnsurePlaceholder creates the directories and writes placeholder.png if absent.
func (s Store) EnsurePlaceholder() error {
	for _, d := range []string{s.Dir, filepath.Join(s.Dir, "artwork"), filepath.Join(s.Dir, "thumb"), filepath.Join(s.Dir, quizDir), filepath.Join(s.Dir, cardDir)} {
		err := os.MkdirAll(d, 0o755) //nolint:gosec // Caddy must be able to traverse these directories
		if err != nil {
			return fmt.Errorf("create %s: %w", d, err)
		}
	}
	p := filepath.Join(s.Dir, "placeholder.png")
	if _, err := os.Stat(p); err == nil {
		return nil
	}
	return writeAtomic(p, placeholderPNG)
}

// Save writes the artwork and its thumbnail (artwork last-but-one: both must
// exist before the status becomes cached, and each file appears atomically).
func (s Store) Save(id int64, artwork, thumb []byte) error {
	name := strconv.FormatInt(id, 10) + ".png"
	if err := writeAtomic(filepath.Join(s.Dir, "thumb", name), thumb); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.Dir, "artwork", name), artwork)
}

// quizDir holds the quiz silhouettes. Their names are random, so a URL says
// nothing about the Pokémon.
const quizDir = "quiz"

// Artwork reads the cached artwork of a Pokémon; the error is fs.ErrNotExist
// when the file is not there. A file over the download limit is an error.
func (s Store) Artwork(id int64) ([]byte, error) {
	f, err := os.Open(filepath.Join(s.Dir, "artwork", strconv.FormatInt(id, 10)+".png"))
	if err != nil {
		return nil, fmt.Errorf("open artwork %d: %w", id, err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxImageBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read artwork %d: %w", id, err)
	}
	if len(data) > maxImageBytes {
		return nil, fmt.Errorf("artwork %d is larger than %d bytes", id, maxImageBytes)
	}
	return data, nil
}

// SaveSilhouette writes quiz/{name}; name is a plain file name.
func (s Store) SaveSilhouette(name string, data []byte) error {
	dir := filepath.Join(s.Dir, quizDir)
	err := os.MkdirAll(dir, 0o755) //nolint:gosec // Caddy must be able to traverse it
	if err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	return writeAtomic(filepath.Join(dir, filepath.Base(name)), data)
}

// HasSilhouette reports whether quiz/{name} exists.
func (s Store) HasSilhouette(name string) bool {
	st, err := os.Stat(filepath.Join(s.Dir, quizDir, filepath.Base(name)))
	return err == nil && st.Mode().IsRegular()
}

// RemoveSilhouette deletes quiz/{name}, if it is there.
func (s Store) RemoveSilhouette(name string) error {
	err := os.Remove(filepath.Join(s.Dir, quizDir, filepath.Base(name)))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove silhouette: %w", err)
	}
	return nil
}

// cardDir holds the card images of the rewards.
const cardDir = "cards"

// SaveCard writes cards/{name}; name is a plain file name.
func (s Store) SaveCard(name string, data []byte) error {
	dir := filepath.Join(s.Dir, cardDir)
	err := os.MkdirAll(dir, 0o755) //nolint:gosec // Caddy must be able to traverse it
	if err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	return writeAtomic(filepath.Join(dir, filepath.Base(name)), data)
}

// HasCard reports whether cards/{name} exists.
func (s Store) HasCard(name string) bool {
	st, err := os.Stat(filepath.Join(s.Dir, cardDir, filepath.Base(name)))
	return err == nil && st.Mode().IsRegular()
}

// RemoveCard deletes cards/{name}, if it is there.
func (s Store) RemoveCard(name string) error {
	err := os.Remove(filepath.Join(s.Dir, cardDir, filepath.Base(name)))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove card image: %w", err)
	}
	return nil
}

// writeAtomic writes to a temp file in the same directory, then renames it.
//
// Ghi ra file tạm rồi đổi tên. Đổi tên là thao tác nguyên tử, nên không ai đọc phải ảnh ghi dở,
// kể cả khi server tắt giữa chừng.
func writeAtomic(path string, data []byte) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp for %s: %w", path, err)
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()
	if _, err = f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %s: %w", tmp, err)
	}
	if err = f.Close(); err != nil {
		return fmt.Errorf("close %s: %w", tmp, err)
	}
	err = os.Chmod(tmp, 0o644) //nolint:gosec // Caddy (another user) must be able to read the images
	if err != nil {
		return fmt.Errorf("chmod %s: %w", tmp, err)
	}
	if err = os.Rename(tmp, path); err != nil {
		return fmt.Errorf("rename to %s: %w", path, err)
	}
	return nil
}
