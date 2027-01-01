// Package tcgdex reads Pokémon trading cards from the public TCGdex API
// (https://tcgdex.dev, no key) and downloads their images. Only TCGdex's own
// two hosts are ever contacted, over https.
package tcgdex

// Client TCGdex cho trang /admin/operations/rewards. Ba giới hạn: chỉ https tới đúng host của TCGdex (chuyển hướng sang
// host khác bị từ chối), mọi response có giới hạn kích thước, ảnh phải giải mã được thành PNG cỡ hợp lý.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The two hosts of TCGdex.
const (
	APIHost    = "api.tcgdex.net"
	AssetsHost = "assets.tcgdex.net"
)

const (
	apiBase      = "https://" + APIHost + "/v2/en"
	maxJSONBytes = 1 << 20
	// MaxImageBytes bounds one card image (high quality PNG is ~400 KB).
	MaxImageBytes = 4 << 20
	minImageSide  = 100
	maxImageSide  = 2048
	attempts      = 3
	attemptLimit  = 8 * time.Second
)

var (
	// ErrNotFound means TCGdex has no such card or image (HTTP 404).
	ErrNotFound = errors.New("tcgdex: not found")
	// ErrBadImage means what was downloaded is not a usable card image.
	ErrBadImage = errors.New("tcgdex: not a usable image")
	// ErrNoImage means the card has no image, or none on the TCGdex host.
	ErrNoImage = errors.New("tcgdex: card has no image")

	errRedirect = errors.New("tcgdex: redirect to another host refused")

	// cardIDs are the ids TCGdex uses ("base1-4", "sm7.5-3", "exu-!").
	cardIDs = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._!?-]{0,63}$`)
	// imagePaths are the paths of card images on the assets host.
	imagePaths = regexp.MustCompile(`^(/[A-Za-z0-9_!?-]+(\.[A-Za-z0-9_!?-]+)*){2,6}$`)
)

// CardSummary is a card in a search result.
type CardSummary struct {
	ID      string `json:"id"`
	LocalID string `json:"localId"`
	Name    string `json:"name"`
	Image   string `json:"image"` // URL without quality and extension; "" = none
}

// Card is one card.
type Card struct {
	CardSummary
	Rarity string `json:"rarity"`
	Set    struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"set"`
}

// Client talks to TCGdex.
type Client struct {
	http    *http.Client
	ua      string
	backoff time.Duration
}

// Option changes a Client.
type Option func(*Client)

// WithTransport replaces the network (tests).
func WithTransport(rt http.RoundTripper) Option { return func(c *Client) { c.http.Transport = rt } }

// WithBackoff sets the pause before the second attempt; the third waits twice
// as long.
func WithBackoff(d time.Duration) Option { return func(c *Client) { c.backoff = d } }

// NewClient builds a client that sends userAgent.
func NewClient(userAgent string, opts ...Option) *Client {
	c := &Client{ua: userAgent, backoff: 300 * time.Millisecond, http: &http.Client{
		Timeout: attemptLimit,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || req.URL.Scheme != "https" || req.URL.Host != via[0].URL.Host {
				return errRedirect
			}
			return nil
		},
	}}
	for _, o := range opts {
		o(c)
	}
	return c
}

// ValidImage reports whether base is a card image URL of the TCGdex assets
// host, safe to download and to show.
func ValidImage(base string) bool {
	u, err := url.Parse(base)
	return err == nil && u.Scheme == "https" && u.Host == AssetsHost && u.User == nil &&
		u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && u.RawPath == "" && imagePaths.MatchString(u.Path)
}

// Search returns the cards whose name contains name and that have an image,
// page counting from 1.
func (c *Client) Search(ctx context.Context, name string, page, pageSize int) ([]CardSummary, error) {
	q := url.Values{
		"name":                    {name},
		"image":                   {"notnull:"},
		"pagination:page":         {strconv.Itoa(page)},
		"pagination:itemsPerPage": {strconv.Itoa(pageSize)},
	}
	var found []CardSummary
	if err := c.getJSON(ctx, apiBase+"/cards?"+q.Encode(), &found); err != nil {
		return nil, fmt.Errorf("search cards: %w", err)
	}
	out := make([]CardSummary, 0, len(found))
	for _, b := range found {
		if cardIDs.MatchString(b.ID) && ValidImage(b.Image) {
			out = append(out, b)
		}
	}
	return out, nil
}

// Card returns the card id; ErrNotFound.
func (c *Client) Card(ctx context.Context, id string) (Card, error) {
	if !cardIDs.MatchString(id) {
		return Card{}, ErrNotFound
	}
	var card Card
	if err := c.getJSON(ctx, apiBase+"/cards/"+url.PathEscape(id), &card); err != nil {
		return Card{}, fmt.Errorf("get card %s: %w", id, err)
	}
	if card.ID != id || strings.TrimSpace(card.Name) == "" {
		return Card{}, fmt.Errorf("get card %s: unexpected response", id)
	}
	return card, nil
}

// Image downloads the high quality PNG (600 x 825) of a card image URL and
// checks that it is one.
func (c *Client) Image(ctx context.Context, base string) ([]byte, error) {
	if !ValidImage(base) {
		return nil, ErrNoImage
	}
	data, err := c.get(ctx, base+"/high.png", MaxImageBytes)
	if err != nil {
		return nil, fmt.Errorf("download card image: %w", err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data)) // the size, before any pixel is allocated
	if err != nil || cfg.Width < minImageSide || cfg.Height < minImageSide || cfg.Width > maxImageSide || cfg.Height > maxImageSide {
		return nil, ErrBadImage
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		return nil, ErrBadImage
	}
	return data, nil
}

func (c *Client) getJSON(ctx context.Context, target string, v any) error {
	data, err := c.get(ctx, target, maxJSONBytes)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

// get reads target, at most limit bytes. Network errors, 429 and 5xx are tried
// again.
func (c *Client) get(ctx context.Context, target string, limit int) ([]byte, error) {
	var err error
	for i := range attempts {
		if i > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(c.backoff << (i - 1)):
			}
		}
		var data []byte
		var again bool
		if data, again, err = c.once(ctx, target, limit); err == nil || !again {
			return data, err
		}
	}
	return nil, err
}

func (c *Client) once(ctx context.Context, target string, limit int) (data []byte, again bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", c.ua)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, ctx.Err() == nil && !errors.Is(err, errRedirect), err
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, false, ErrNotFound
	case resp.StatusCode != http.StatusOK:
		return nil, resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err = io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return nil, ctx.Err() == nil, fmt.Errorf("read response: %w", err)
	}
	if len(data) > limit {
		return nil, false, fmt.Errorf("response is larger than %d bytes", limit)
	}
	return data, false, nil
}
