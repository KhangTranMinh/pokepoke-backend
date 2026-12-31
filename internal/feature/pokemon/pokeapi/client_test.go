package pokeapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func fast(int) time.Duration { return time.Millisecond }

// fixtureServer serves testdata at the PokeAPI paths and records hits.
func fixtureServer(t *testing.T, wrap func(http.Handler) http.Handler) *httptest.Server {
	t.Helper()
	files := map[string]string{
		"/api/v2/pokemon":             "pokemon_list.json",
		"/api/v2/pokemon/1":           "pokemon_1.json",
		"/api/v2/pokemon/128":         "pokemon_128.json",
		"/api/v2/pokemon/133":         "pokemon_133.json",
		"/api/v2/pokemon-species/1":   "pokemon-species_1.json",
		"/api/v2/pokemon-species/133": "pokemon-species_133.json",
		"/api/v2/evolution-chain/1":   "evolution-chain_1.json",
		"/api/v2/evolution-chain/67":  "evolution-chain_67.json",
	}
	var h http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f, ok := files[strings.TrimRight(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		raw, err := os.ReadFile(filepath.Join("testdata", f))
		if err != nil {
			t.Error(err)
			http.Error(w, "fixture", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	})
	if wrap != nil {
		h = wrap(h)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func newClient(t *testing.T, srv *httptest.Server, opts ...Option) *Client {
	t.Helper()
	c, err := NewClient(srv.URL+"/api/v2/", append([]Option{WithBackoff(fast)}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestNewClient_RejectsBadBaseURL(t *testing.T) {
	for _, u := range []string{"", "pokeapi.co/api/v2", "ftp://x/y", "http://"} {
		if _, err := NewClient(u); err == nil {
			t.Errorf("NewClient(%q) succeeded", u)
		}
	}
}

func TestClient_FetchDetailEevee(t *testing.T) {
	var paths []string
	var mu sync.Mutex
	srv := fixtureServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			paths = append(paths, r.URL.Path)
			mu.Unlock()
			next.ServeHTTP(w, r)
		})
	})
	d, err := newClient(t, srv).FetchDetail(context.Background(), 133)
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "eevee" || len(d.EvolutionChain.EvolvesTo) != 8 {
		t.Errorf("detail = %+v", d)
	}
	want := "/api/v2/pokemon/133 /api/v2/pokemon-species/133 /api/v2/evolution-chain/67"
	if got := strings.Join(paths, " "); got != want {
		t.Errorf("calls = %q, want %q", got, want)
	}
}

func TestClient_ListPokemon(t *testing.T) {
	var query string
	srv := fixtureServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			query = r.URL.RawQuery
			next.ServeHTTP(w, r)
		})
	})
	items, err := newClient(t, srv).ListPokemon(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 5 || items[0] != (ListItem{1, "bulbasaur"}) || items[4].ID != 5 {
		t.Errorf("items = %+v", items)
	}
	if query != "offset=0&limit=100000" {
		t.Errorf("query = %q", query)
	}
}

func TestClient_ListPokemonBadURLIsUpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"name":"x","url":"https://pokeapi.co/api/v2/pokemon/"}]}`))
	}))
	defer srv.Close()
	if _, err := newClient(t, srv).ListPokemon(context.Background()); !errors.Is(err, ErrUpstream) {
		t.Errorf("err = %v, want ErrUpstream", err)
	}
}

func TestClient_NotFoundIsSentinelAndNotRetried(t *testing.T) {
	var hits atomic.Int32
	srv := fixtureServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); next.ServeHTTP(w, r) })
	})
	_, err := newClient(t, srv).Pokemon(context.Background(), 99999999)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if errors.Is(err, ErrUpstream) {
		t.Error("404 must not be reported as upstream failure")
	}
	if hits.Load() != 1 {
		t.Errorf("hits = %d, want 1 (no retry on 404)", hits.Load())
	}
}

func TestClient_FetchDetailMissingPokemonIsNotFound(t *testing.T) {
	srv := fixtureServer(t, nil)
	if _, err := newClient(t, srv).FetchDetail(context.Background(), 424242); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestClient_FetchDetailMissingChainIsUpstreamError(t *testing.T) {
	// pokemon 128 + its species exist in the fixture set? species 128 is not served -> 404 on species.
	srv := fixtureServer(t, nil)
	_, err := newClient(t, srv).FetchDetail(context.Background(), 128)
	if !errors.Is(err, ErrUpstream) || errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrUpstream (not ErrNotFound)", err)
	}
}

// flaky answers the first n requests with status, then serves the fixtures.
func flaky(n int32, status int, hits *atomic.Int32) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if hits.Add(1) <= n {
				w.WriteHeader(status)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func TestClient_RetriesTransientStatusThenSucceeds(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusBadGateway, http.StatusTooManyRequests} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var hits atomic.Int32
			srv := fixtureServer(t, flaky(2, status, &hits))
			p, err := newClient(t, srv).Pokemon(context.Background(), 1)
			if err != nil {
				t.Fatal(err)
			}
			if p.Name != "bulbasaur" || hits.Load() != 3 {
				t.Errorf("name=%s hits=%d, want bulbasaur after 3 attempts", p.Name, hits.Load())
			}
		})
	}
}

func TestClient_GivesUpAfterThreeAttempts(t *testing.T) {
	var hits atomic.Int32
	srv := fixtureServer(t, flaky(100, http.StatusServiceUnavailable, &hits))
	_, err := newClient(t, srv).Pokemon(context.Background(), 1)
	if !errors.Is(err, ErrUpstream) {
		t.Fatalf("err = %v, want ErrUpstream", err)
	}
	if hits.Load() != 3 {
		t.Errorf("hits = %d, want 3", hits.Load())
	}
}

func TestClient_DoesNotRetryOtherClientErrors(t *testing.T) {
	var hits atomic.Int32
	srv := fixtureServer(t, flaky(100, http.StatusForbidden, &hits))
	_, err := newClient(t, srv).Pokemon(context.Background(), 1)
	if !errors.Is(err, ErrUpstream) || hits.Load() != 1 {
		t.Errorf("err = %v hits = %d, want ErrUpstream after 1 hit", err, hits.Load())
	}
}

func TestClient_BadJSONIsUpstreamErrorWithoutRetry(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("<html>not json"))
	}))
	defer srv.Close()
	_, err := newClient(t, srv).Pokemon(context.Background(), 1)
	if !errors.Is(err, ErrUpstream) || hits.Load() != 1 {
		t.Errorf("err = %v hits = %d", err, hits.Load())
	}
}

func TestClient_NetworkErrorRetriedThenUpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // connection refused
	c, err := NewClient(url+"/api/v2", WithBackoff(fast))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Pokemon(context.Background(), 1); !errors.Is(err, ErrUpstream) {
		t.Errorf("err = %v, want ErrUpstream", err)
	}
}

func TestClient_TimeoutIsRetriedThenSucceeds(t *testing.T) {
	var hits atomic.Int32
	release := make(chan struct{})
	srv := fixtureServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if hits.Add(1) == 1 {
				select { // hang until the client gives up
				case <-r.Context().Done():
				case <-release:
				}
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	t.Cleanup(func() { close(release) })
	c := newClient(t, srv, WithTimeout(50*time.Millisecond))
	p, err := c.Pokemon(context.Background(), 1)
	if err != nil || p.Name != "bulbasaur" || hits.Load() != 2 {
		t.Errorf("p=%s err=%v hits=%d", p.Name, err, hits.Load())
	}
}

func TestClient_TimeoutEveryAttemptGivesUp(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(func() { close(release); srv.Close() })
	c := newClient(t, srv, WithTimeout(30*time.Millisecond))
	_, err := c.Pokemon(context.Background(), 1)
	if !errors.Is(err, ErrUpstream) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want ErrUpstream wrapping a deadline error", err)
	}
}

func TestClient_ContextCancelStopsRetries(t *testing.T) {
	var hits atomic.Int32
	srv := fixtureServer(t, flaky(100, http.StatusInternalServerError, &hits))
	ctx, cancel := context.WithCancel(context.Background())
	c := newClient(t, srv, WithBackoff(func(int) time.Duration {
		cancel() // cancel while waiting to retry
		return time.Hour
	}))
	start := time.Now()
	_, err := c.Pokemon(ctx, 1)
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrUpstream) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if hits.Load() != 1 || time.Since(start) > 5*time.Second {
		t.Errorf("hits = %d after %v", hits.Load(), time.Since(start))
	}
}

func TestClient_CancelledContextDuringRequest(t *testing.T) {
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-started; cancel() }()
	_, err := newClient(t, srv).Pokemon(ctx, 1)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestClient_ContextCancelledWhileWaitingForSlot(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		started <- struct{}{}
		<-release
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := newClient(t, srv, WithMaxConcurrent(1))
	done := make(chan error, 1)
	go func() { _, err := c.Pokemon(context.Background(), 1); done <- err }()
	<-started // slot is now held

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := c.Pokemon(ctx, 2); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want deadline exceeded while queued", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Errorf("first request: %v", err)
	}
}

func TestClient_ConcurrencyLimitHonored(t *testing.T) {
	const limit, total = 2, 8
	var cur, peak atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := cur.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		cur.Add(-1)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := newClient(t, srv, WithMaxConcurrent(limit))

	var wg sync.WaitGroup
	for i := range total {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Pokemon(context.Background(), i+1); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if peak.Load() != limit {
		t.Errorf("peak concurrency = %d, want %d", peak.Load(), limit)
	}
}

func TestClient_SendsUserAgentAndAccept(t *testing.T) {
	var ua, accept []string
	var mu sync.Mutex
	srv := fixtureServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			ua = append(ua, r.Header.Get("User-Agent"))
			accept = append(accept, r.Header.Get("Accept"))
			mu.Unlock()
			next.ServeHTTP(w, r)
		})
	})
	if _, err := newClient(t, srv).Pokemon(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := newClient(t, srv, WithUserAgent("pokepoke-backend/abc123")).Pokemon(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if ua[0] != "pokepoke-backend" || ua[1] != "pokepoke-backend/abc123" || accept[0] != "application/json" {
		t.Errorf("ua=%v accept=%v", ua, accept)
	}
}

func TestClient_DefaultBackoffDoubles(t *testing.T) {
	c, err := NewClient(DefaultBaseURL)
	if err != nil {
		t.Fatal(err)
	}
	if c.backoff(1) != 500*time.Millisecond || c.backoff(2) != time.Second {
		t.Errorf("backoff = %v, %v", c.backoff(1), c.backoff(2))
	}
}

func TestClient_OptionsApplied(t *testing.T) {
	c, err := NewClient(DefaultBaseURL, WithMaxAttempts(0), WithMaxConcurrent(0), WithLogger(slog.Default()), WithHTTPClient(&http.Client{}))
	if err != nil {
		t.Fatal(err)
	}
	if c.attempts != 1 || cap(c.sem) != 1 {
		t.Errorf("attempts=%d sem=%d, want clamped to 1", c.attempts, cap(c.sem))
	}
}
