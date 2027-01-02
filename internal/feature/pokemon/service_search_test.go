package pokemon

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/server"
)

func searchEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	e.cat.set(li(1, "bulbasaur", 25, "pikachu", 26, "raichu", 172, "pichu"), nil)
	if err := e.svc.SyncCatalog(t.Context()); err != nil {
		t.Fatal(err)
	}
	return e
}

func searchIDs(t *testing.T, e *env, query string) []int64 {
	t.Helper()
	rec := get(e.handler(), "/v1/pokemon/search?"+query)
	if rec.Code != 200 {
		t.Fatalf("%s: %d %s", query, rec.Code, rec.Body)
	}
	var res SearchResult
	if err := jsonUnmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, it := range res.Items {
		ids = append(ids, it.ID)
	}
	return ids
}

func TestSearchHandler_ExactTypoIdAndEmpty(t *testing.T) {
	e := searchEnv(t)
	if got := searchIDs(t, e, "q=pikachu"); len(got) == 0 || got[0] != 25 {
		t.Fatalf("exact: %v", got)
	}
	if got := searchIDs(t, e, "q=pikahcu"); len(got) == 0 || got[0] != 25 {
		t.Fatalf("typo: %v", got)
	}
	if got := searchIDs(t, e, "q=25"); len(got) == 0 || got[0] != 25 {
		t.Fatalf("id: %v", got)
	}
	if got := searchIDs(t, e, "q=zzzzzzzz"); len(got) != 0 {
		t.Fatalf("no match must be an empty list, got %#v", got)
	}
	rec := get(e.handler(), "/v1/pokemon/search?q=zzzzzzzz")
	if !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("%s", rec.Body)
	}
	if got := searchIDs(t, e, "q=chu&limit=1"); len(got) != 1 {
		t.Fatalf("limit: %v", got)
	}
	// Normalisation is echoed and items look like list items.
	rec = get(e.handler(), "/v1/pokemon/search?q="+url.QueryEscape("  PIKAchu! "))
	if !strings.Contains(rec.Body.String(), `"query":"pikachu"`) || !strings.Contains(rec.Body.String(), `"thumbnailUrl":"`+imgBase+`/placeholder.png"`) {
		t.Fatalf("%s", rec.Body)
	}
}

func TestSearchHandler_InvalidParams(t *testing.T) {
	e := searchEnv(t)
	for _, q := range []string{"", "q=", "q=%20%20", "q=!!!", "q=" + strings.Repeat("a", 51), "q=a&limit=0", "q=a&limit=51", "q=a&limit=x"} {
		rec := get(e.handler(), "/v1/pokemon/search?"+q)
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), "invalid_parameter") {
			t.Errorf("%q: %d %s", q, rec.Code, rec.Body)
		}
	}
}

func TestSearch_BeforeSync503AndIndexRebuiltAfterSync(t *testing.T) {
	e := newEnv(t)
	if rec := get(e.handler(), "/v1/pokemon/search?q=pika"); rec.Code != 503 {
		t.Fatalf("%d", rec.Code)
	}
	e.cat.set(li(25, "pikachu"), nil)
	_ = e.svc.SyncCatalog(t.Context())
	if got := searchIDs(t, e, "q=pika"); len(got) != 1 {
		t.Fatalf("%v", got)
	}
	// pikachu disappears upstream, raichu appears: the index follows the sync.
	e.cat.set(li(26, "raichu"), nil)
	_ = e.svc.SyncCatalog(t.Context())
	if got := searchIDs(t, e, "q=pika"); len(got) != 0 {
		t.Fatalf("hidden item still found: %v", got)
	}
	if got := searchIDs(t, e, "q=raichu"); len(got) != 1 || got[0] != 26 {
		t.Fatalf("%v", got)
	}
}

func TestSearch_ETagAndRoutePrecedence(t *testing.T) {
	e := searchEnv(t)
	h := e.handler()
	rec := get(h, "/v1/pokemon/search?q=pika")
	etag := rec.Header().Get("ETag")
	if etag == "" || rec.Header().Get("Cache-Control") == "" {
		t.Fatal("cache headers missing")
	}
	if get(h, "/v1/pokemon/search?q=pika", "If-None-Match", etag).Code != 304 {
		t.Fatal("want 304")
	}
}

func TestSearchHandler_ServiceErrorsMapToCodes(t *testing.T) {
	for err, want := range map[error]int{ErrNotReady: 503, ErrInvalidQuery: 400, errors.New("boom"): 500} {
		h := server.NewHandler(quiet, nil, NewHandler(failingLister{err}, quiet).Register)
		if rec := get(h, "/v1/pokemon/search?q=a"); rec.Code != want {
			t.Errorf("%v: %d want %d", err, rec.Code, want)
		}
	}
}

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }
