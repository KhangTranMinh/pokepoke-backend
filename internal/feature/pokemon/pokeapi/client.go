// Package pokeapi is the client, DTOs and mapper for PokeAPI (docs/design.md §5).
// The server is the only component that talks to PokeAPI.
package pokeapi

// Chỗ duy nhất server đóng vai CLIENT: gọi pokeapi.co. Tương đương Retrofit + OkHttp với timeout và retry tự viết.
// App không gọi PokeAPI nữa; nó gọi backend này, và backend giữ bản lưu trong SQLite.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Sentinel errors. Match with errors.Is.
var (
	// ErrNotFound: PokeAPI answered 404 for the resource.
	ErrNotFound = errors.New("pokeapi: not found")
	// ErrUpstream: PokeAPI is unreachable or misbehaving after retries
	// (network error, timeout, 5xx, 429, unexpected 4xx, bad JSON). The HTTP
	// layer maps it to 502 upstream_unavailable (api.md §7).
	ErrUpstream = errors.New("pokeapi: upstream unavailable")
)

// Defaults (docs/design.md §2, §5).
const (
	DefaultBaseURL       = "https://pokeapi.co/api/v2/"
	DefaultUserAgent     = "pokepoke-backend"
	DefaultTimeout       = 10 * time.Second // per attempt
	DefaultMaxAttempts   = 3
	DefaultMaxConcurrent = 4
	defaultBackoffBase   = 500 * time.Millisecond
	maxBodyBytes         = 16 << 20
	// catalogLimit asks for the whole catalog in one request (design.md §5.1).
	catalogLimit = 100000
)

// Client talks to PokeAPI with a per-attempt timeout, retries and a cap on
// concurrent requests. Safe for concurrent use.
//
// sem là channel có sức chứa cố định, dùng như Semaphore của coroutine: muốn gọi phải gửi được một phần tử vào,
// xong thì lấy ra. Đầy thì chờ, nên không bao giờ có quá 4 request cùng lúc tới PokeAPI.
type Client struct {
	base      string
	http      *http.Client
	userAgent string
	timeout   time.Duration
	attempts  int
	backoff   func(attempt int) time.Duration // wait after failed attempt n (1-based)
	sem       chan struct{}
	log       *slog.Logger
}

// Option customises a Client.
//
// "Functional options": cách Go thay cho tham số mặc định / Builder. NewClient(url) dùng mặc định,
// NewClient(url, WithTimeout(...)) đổi một thứ. Chủ yếu để test rút ngắn thời gian chờ.
type Option func(*Client)

// WithHTTPClient replaces the transport (tests).
func WithHTTPClient(h *http.Client) Option { return func(c *Client) { c.http = h } }

// WithUserAgent sets the User-Agent header, e.g. "pokepoke-backend/<version>".
func WithUserAgent(ua string) Option { return func(c *Client) { c.userAgent = ua } }

// WithTimeout sets the per-attempt timeout.
func WithTimeout(d time.Duration) Option { return func(c *Client) { c.timeout = d } }

// WithMaxAttempts sets the total number of attempts per request (>= 1).
func WithMaxAttempts(n int) Option { return func(c *Client) { c.attempts = n } }

// WithBackoff sets the wait after the n-th failed attempt (1-based). Tests use
// a near-zero one.
func WithBackoff(f func(attempt int) time.Duration) Option { return func(c *Client) { c.backoff = f } }

// WithMaxConcurrent caps simultaneous in-flight HTTP requests (>= 1).
func WithMaxConcurrent(n int) Option {
	return func(c *Client) { c.sem = make(chan struct{}, max(n, 1)) }
}

// WithLogger sets the logger used for retry warnings.
func WithLogger(l *slog.Logger) Option { return func(c *Client) { c.log = l } }

// NewClient builds a Client for baseURL (e.g. DefaultBaseURL).
func NewClient(baseURL string, opts ...Option) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("pokeapi: invalid base URL %q (want http(s)://host/path)", baseURL)
	}
	c := &Client{
		base:      strings.TrimRight(baseURL, "/"),
		http:      &http.Client{},
		userAgent: DefaultUserAgent,
		timeout:   DefaultTimeout,
		attempts:  DefaultMaxAttempts,
		backoff:   func(n int) time.Duration { return defaultBackoffBase << (n - 1) }, // 500 ms, 1 s
		sem:       make(chan struct{}, DefaultMaxConcurrent),
		log:       slog.Default(),
	}
	for _, o := range opts {
		o(c)
	}
	c.attempts = max(c.attempts, 1)
	return c, nil
}

// ListPokemon returns the whole catalog in PokeAPI order (design.md §5.1).
func (c *Client) ListPokemon(ctx context.Context) ([]ListItem, error) {
	var l pokemonList
	if err := c.get(ctx, "/pokemon?offset=0&limit="+strconv.Itoa(catalogLimit), &l); err != nil {
		return nil, err
	}
	items := make([]ListItem, 0, len(l.Results))
	for _, r := range l.Results {
		id, err := IDFromURL(r.URL)
		if err != nil {
			return nil, fmt.Errorf("%w: pokemon list item %q: %w", ErrUpstream, r.Name, err)
		}
		items = append(items, ListItem{ID: id, Name: r.Name})
	}
	return items, nil
}

// Pokemon fetches GET /pokemon/{id}.
func (c *Client) Pokemon(ctx context.Context, id int) (Pokemon, error) {
	var p Pokemon
	err := c.get(ctx, "/pokemon/"+strconv.Itoa(id), &p)
	return p, err
}

// Species fetches GET /pokemon-species/{id}.
func (c *Client) Species(ctx context.Context, id int) (Species, error) {
	var s Species
	err := c.get(ctx, "/pokemon-species/"+strconv.Itoa(id), &s)
	return s, err
}

// EvolutionChain fetches GET /evolution-chain/{id}.
func (c *Client) EvolutionChain(ctx context.Context, id int) (EvolutionChain, error) {
	var e EvolutionChain
	err := c.get(ctx, "/evolution-chain/"+strconv.Itoa(id), &e)
	return e, err
}

// FetchDetail runs pokemon -> pokemon-species -> evolution-chain (design.md §5.2,
// species and chain ids come from the URLs in the previous response) and maps
// the result. FetchedAt is left for the caller. ErrNotFound if the Pokémon
// does not exist; a 404 on species / chain is an upstream inconsistency and is
// reported as ErrUpstream.
//
// Ba request nối tiếp mà trước đây app phải tự gọi, vì mỗi URL sau nằm trong response trước.
// Bây giờ app chỉ cần một GET /v1/pokemon/{id}.
func (c *Client) FetchDetail(ctx context.Context, id int) (Detail, error) {
	p, err := c.Pokemon(ctx, id)
	if err != nil {
		return Detail{}, err
	}
	speciesID, err := IDFromURL(p.Species.URL)
	if err != nil {
		return Detail{}, fmt.Errorf("%w: pokemon %d species: %w", ErrUpstream, id, err)
	}
	s, err := c.Species(ctx, speciesID)
	if err != nil {
		return Detail{}, relatedErr(err, "species", speciesID)
	}
	chainID, err := IDFromURL(s.EvolutionChain.URL)
	if err != nil {
		return Detail{}, fmt.Errorf("%w: species %d evolution chain: %w", ErrUpstream, speciesID, err)
	}
	chain, err := c.EvolutionChain(ctx, chainID)
	if err != nil {
		return Detail{}, relatedErr(err, "evolution chain", chainID)
	}
	d, err := MapDetail(p, chain)
	if err != nil {
		return Detail{}, fmt.Errorf("%w: %w", ErrUpstream, err)
	}
	return d, nil
}

func relatedErr(err error, what string, id int) error {
	if errors.Is(err, ErrNotFound) {
		return fmt.Errorf("%w: %s %d referenced by a pokemon is missing", ErrUpstream, what, id)
	}
	return err
}

// get performs GET base+path with retries and decodes the JSON body into out.
//
// Thử lại tối đa 3 lần, chỉ với lỗi tạm thời (mạng, timeout, 5xx, 429). Chờ 500 ms rồi 1 s giữa các lần.
// 404 không thử lại: gọi lại cũng vẫn 404.
func (c *Client) get(ctx context.Context, path string, out any) error {
	target := c.base + path
	var lastErr error
	for attempt := 1; attempt <= c.attempts; attempt++ {
		body, retry, err := c.attemptOnce(ctx, target)
		if err == nil {
			if err := json.Unmarshal(body, out); err != nil {
				return fmt.Errorf("%w: decode %s: %w", ErrUpstream, path, err)
			}
			return nil
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("pokeapi: get %s: %w", path, ctxErr)
		}
		if !retry {
			return err
		}
		lastErr = err
		if attempt == c.attempts {
			break
		}
		wait := c.backoff(attempt)
		c.log.Warn("pokeapi request failed, retrying", "path", path, "attempt", attempt, "wait", wait, "error", err)
		if err := sleep(ctx, wait); err != nil {
			return fmt.Errorf("pokeapi: get %s: %w", path, err)
		}
	}
	return fmt.Errorf("%w: get %s failed after %d attempts: %w", ErrUpstream, path, c.attempts, lastErr)
}

// attemptOnce does one HTTP round trip under the concurrency limit. retry says
// whether the failure is transient (network, timeout, 5xx, 429).
func (c *Client) attemptOnce(ctx context.Context, target string) (body []byte, retry bool, err error) {
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return nil, false, ctx.Err()
	}

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, false, fmt.Errorf("%w: build request: %w", ErrUpstream, err)
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, true, err // network error or timeout
	}
	defer func() { _ = resp.Body.Close() }() // body already read or abandoned; nothing to act on

	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, false, ErrNotFound
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return nil, true, fmt.Errorf("status %d", resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return nil, false, fmt.Errorf("%w: unexpected status %d", ErrUpstream, resp.StatusCode)
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return nil, true, fmt.Errorf("read body: %w", err)
	}
	return body, false, nil
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
