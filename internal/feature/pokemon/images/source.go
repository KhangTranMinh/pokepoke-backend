package images

// Tải ảnh gốc.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	_ "embed" // placeholder.png
)

// DefaultSourceBaseURL is the official-artwork directory of the PokeAPI sprites repo.
const DefaultSourceBaseURL = "https://raw.githubusercontent.com/PokeAPI/sprites/master/sprites/pokemon/other/official-artwork"

// maxImageBytes bounds one download (artwork is ~100-300 KB).
const maxImageBytes = 8 << 20

// ErrNotFound means the source has no image for the id (HTTP 404).
var ErrNotFound = errors.New("images: not found at source")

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
