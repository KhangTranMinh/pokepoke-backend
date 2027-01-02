package pokemon

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/pokeapi"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/server"
)

func decodePage(t *testing.T, rec *httptest.ResponseRecorder) ListPage {
	t.Helper()
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var p ListPage
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestList_ImageURLsPointToServerAndTypesAreArrays(t *testing.T) {
	e := newEnv(t)
	e.cat.set(li(1, "bulbasaur", 2, "ivysaur", 3, "venusaur", 4, "charmander"), nil)
	_ = e.svc.SyncCatalog(t.Context())
	for _, q := range []string{
		`UPDATE pokemon SET types='["grass","poison"]', image_status='cached' WHERE id=1`,
		`UPDATE pokemon SET image_status='missing' WHERE id=2`,
		`UPDATE pokemon SET types='garbage' WHERE id=3`,
	} {
		if _, err := e.db.Write.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	rec := get(e.handler(), "/v1/pokemon?limit=10")
	p := decodePage(t, rec)
	want := []Item{
		{1, "bulbasaur", imgBase + "/artwork/1.png", imgBase + "/thumb/1.png", []string{"grass", "poison"}},
		{2, "ivysaur", imgBase + "/placeholder.png", imgBase + "/placeholder.png", []string{}},
		{3, "venusaur", imgBase + "/placeholder.png", imgBase + "/placeholder.png", []string{}},
		{4, "charmander", imgBase + "/placeholder.png", imgBase + "/placeholder.png", []string{}},
	}
	for i, w := range want {
		g := p.Items[i]
		if g.ID != w.ID || g.ImageURL != w.ImageURL || g.ThumbnailURL != w.ThumbnailURL || strings.Join(g.Types, ",") != strings.Join(w.Types, ",") {
			t.Errorf("item %d = %+v, want %+v", i, g, w)
		}
	}
	if !strings.Contains(rec.Body.String(), `"types":[]`) || strings.Contains(rec.Body.String(), "null") {
		t.Errorf("body has null / missing empty array: %s", rec.Body)
	}
}

func TestListHandler_PaginationDefaultsAndOffsetBeyondTotal(t *testing.T) {
	e := newEnv(t)
	var items []pokeapi.ListItem
	for i := 1; i <= 30; i++ {
		items = append(items, pokeapi.ListItem{ID: i, Name: "p" + string(rune('a'+i%26)) + string(rune('a'+i/26))})
	}
	e.cat.set(items, nil)
	_ = e.svc.SyncCatalog(t.Context())
	h := e.handler()

	p := decodePage(t, get(h, "/v1/pokemon"))
	if p.Offset != 0 || p.Limit != 20 || p.Total != 30 || len(p.Items) != 20 || p.Items[0].ID != 1 {
		t.Errorf("default page = %+v", p)
	}
	p = decodePage(t, get(h, "/v1/pokemon?offset=20&limit=20"))
	if len(p.Items) != 10 || p.Items[0].ID != 21 || p.Offset != 20 {
		t.Errorf("second page = %+v", p)
	}
	rec := get(h, "/v1/pokemon?offset=30&limit=5")
	p = decodePage(t, rec)
	if p.Total != 30 || len(p.Items) != 0 || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Errorf("offset >= total: %s", rec.Body)
	}
	if p = decodePage(t, get(h, "/v1/pokemon?limit=100")); len(p.Items) != 30 {
		t.Errorf("limit=100: %d items", len(p.Items))
	}
}

func TestListHandler_InvalidParametersReturn400(t *testing.T) {
	e := newEnv(t)
	e.cat.set(li(1, "a"), nil)
	_ = e.svc.SyncCatalog(t.Context())
	h := e.handler()
	for _, q := range []string{"limit=0", "limit=101", "limit=-1", "limit=abc", "limit=", "offset=-1", "offset=x", "offset=", "offset=1.5"} {
		t.Run(q, func(t *testing.T) {
			rec := get(h, "/v1/pokemon?"+q)
			var body struct {
				Error struct{ Code, RequestID string }
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &body)
			if rec.Code != 400 || body.Error.Code != "invalid_parameter" || body.Error.RequestID == "" {
				t.Errorf("status=%d body=%s", rec.Code, rec.Body)
			}
			if rec.Header().Get("Cache-Control") != "" {
				t.Error("errors must not carry Cache-Control")
			}
		})
	}
}

func TestListHandler_ETagAndIfNoneMatchReturn304(t *testing.T) {
	e := newEnv(t)
	e.cat.set(li(1, "a", 2, "b"), nil)
	_ = e.svc.SyncCatalog(t.Context())
	h := e.handler()

	rec := get(h, "/v1/pokemon?limit=2")
	etag := rec.Header().Get("ETag")
	if rec.Code != 200 || etag == "" || rec.Header().Get("Cache-Control") != "public, max-age=300" {
		t.Fatalf("status=%d etag=%q cc=%q", rec.Code, etag, rec.Header().Get("Cache-Control"))
	}
	for _, inm := range []string{etag, "W/" + etag, `"zzz", ` + etag, "*"} {
		r := get(h, "/v1/pokemon?limit=2", "If-None-Match", inm)
		if r.Code != 304 || r.Body.Len() != 0 || r.Header().Get("ETag") != etag || r.Header().Get("Cache-Control") == "" {
			t.Errorf("If-None-Match %q: status=%d body=%q", inm, r.Code, r.Body)
		}
	}
	if r := get(h, "/v1/pokemon?limit=2", "If-None-Match", `"other"`); r.Code != 200 {
		t.Errorf("mismatch status = %d", r.Code)
	}
	if r := get(h, "/v1/pokemon?limit=1"); r.Header().Get("ETag") == etag {
		t.Error("different page must have a different ETag")
	}

	// Catalog content changes -> ETag changes -> old validator gets 200.
	e.cat.set(li(1, "a", 2, "b2"), nil)
	if err := e.svc.SyncCatalog(t.Context()); err != nil {
		t.Fatal(err)
	}
	r := get(h, "/v1/pokemon?limit=2", "If-None-Match", etag)
	if r.Code != 200 || r.Header().Get("ETag") == etag {
		t.Errorf("after change: status=%d etag=%q", r.Code, r.Header().Get("ETag"))
	}
}

func TestListHandler_BeforeFirstSyncReturns503NotReady(t *testing.T) {
	e := newEnv(t)
	rec := get(e.handler(), "/v1/pokemon")
	if rec.Code != 503 || !strings.Contains(rec.Body.String(), "not_ready") || rec.Header().Get("Cache-Control") != "" {
		t.Errorf("status=%d body=%s", rec.Code, rec.Body)
	}
}

func TestListHandler_StoreErrorReturns500WithoutDetails(t *testing.T) {
	e := newEnv(t)
	e.cat.set(li(1, "a"), nil)
	_ = e.svc.SyncCatalog(t.Context())
	_ = e.db.Close()
	rec := get(e.handler(), "/v1/pokemon")
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), "internal_error") || strings.Contains(rec.Body.String(), "sql") {
		t.Errorf("status=%d body=%s", rec.Code, rec.Body)
	}
}

func TestListHandler_ServiceErrorsMapToCodes(t *testing.T) {
	for err, want := range map[error]int{ErrNotReady: 503, errors.New("boom"): 500} {
		h := server.NewHandler(quiet, nil, NewHandler(failingLister{err}, quiet).Register)
		if rec := get(h, "/v1/pokemon"); rec.Code != want {
			t.Errorf("%v: status %d, want %d", err, rec.Code, want)
		}
	}
}
