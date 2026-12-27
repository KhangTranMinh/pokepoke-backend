package favourite

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/server"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

const imgBase = "https://pokepoke-dev.duckdns.org/images"

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type env struct {
	db   *db.DB
	clk  *fakeClock
	auth *auth.Service
	svc  *Service
	h    http.Handler
	tokA string
	tokB string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	clk := &fakeClock{t: time.UnixMilli(1_700_000_000_000)}
	if err := d.ApplyCatalog(t.Context(), []db.CatalogItem{{ID: 1, Name: "bulbasaur"}, {ID: 4, Name: "charmander"}, {ID: 7, Name: "squirtle"}, {ID: 25, Name: "pikachu"}}, clk.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.Exec(`UPDATE pokemon SET types='["grass","poison"]', image_status='cached' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	tokens, err := auth.NewJWTIssuer([]auth.SigningKey{{ID: "k1", Secret: []byte("test-signing-key-0123456789abcdef")}}, "https://pokepoke.test", 24*time.Hour, clk)
	if err != nil {
		t.Fatal(err)
	}
	a := auth.NewService(d, tokens, clk, quiet)
	pk := pokemon.NewService(d, nil, clk, imgBase, quiet)
	t.Cleanup(pk.Close)
	svc := NewService(d, pk, clk)
	e := &env{db: d, clk: clk, auth: a, svc: svc}
	e.h = server.NewHandler(quiet, d, NewHandler(svc, a, quiet).Register)
	for _, u := range []struct{ id, email string }{{"ua", "a@x.io"}, {"ub", "b@x.io"}} {
		if err := d.CreateUser(t.Context(), db.NewUser{ID: u.id, Email: u.email, EmailVerified: true, DisplayName: u.id, CreatedAt: clk.Now().UnixMilli()}); err != nil {
			t.Fatal(err)
		}
		s, err := a.NewSession(t.Context(), u.id, "")
		if err != nil {
			t.Fatal(err)
		}
		if u.id == "ua" {
			e.tokA = s.AccessToken
		} else {
			e.tokB = s.AccessToken
		}
	}
	return e
}

func (e *env) do(method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

type listResp struct {
	Items []struct {
		Pokemon pokemon.Item `json:"pokemon"`
		AddedAt string       `json:"addedAt"`
	} `json:"items"`
}

func (e *env) list(t *testing.T, token string) listResp {
	t.Helper()
	rec := e.do(http.MethodGet, "/v1/me/favourites", token)
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	var l listResp
	if err := json.Unmarshal(rec.Body.Bytes(), &l); err != nil {
		t.Fatal(err)
	}
	return l
}

func (e *env) put(t *testing.T, token string, id int) {
	t.Helper()
	if rec := e.do("PUT", "/v1/me/favourites/"+itoa(id), token); rec.Code != 204 {
		t.Fatalf("PUT %d: %d %s", id, rec.Code, rec.Body)
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

func TestPut_IdempotentKeepsAddedAt(t *testing.T) {
	e := newEnv(t)
	e.put(t, e.tokA, 25)
	first := e.list(t, e.tokA).Items[0].AddedAt
	e.clk.Advance(time.Hour)
	e.put(t, e.tokA, 25)
	l := e.list(t, e.tokA)
	if len(l.Items) != 1 || l.Items[0].AddedAt != first {
		t.Fatalf("%+v (want addedAt %s)", l, first)
	}
	if first != "2023-11-14T22:13:20Z" {
		t.Fatal(first)
	}
}

func TestDelete_IdempotentAndOrderNewestFirstWithFullItems(t *testing.T) {
	e := newEnv(t)
	e.put(t, e.tokA, 1)
	e.clk.Advance(time.Minute)
	e.put(t, e.tokA, 25)
	e.put(t, e.tokA, 7) // same millisecond as 25: later insert still comes first
	l := e.list(t, e.tokA)
	if len(l.Items) != 3 || l.Items[0].Pokemon.ID != 7 || l.Items[1].Pokemon.ID != 25 || l.Items[2].Pokemon.ID != 1 {
		t.Fatalf("%+v", l)
	}
	bulba := l.Items[2].Pokemon
	if bulba.Name != "bulbasaur" || bulba.ImageURL != imgBase+"/artwork/1.png" || bulba.ThumbnailURL != imgBase+"/thumb/1.png" || len(bulba.Types) != 2 {
		t.Fatalf("item must look like a list item: %+v", bulba)
	}
	if pk := l.Items[0].Pokemon; pk.ImageURL != imgBase+"/placeholder.png" || pk.Types == nil {
		t.Fatalf("%+v", pk)
	}
	for range 2 { // removing twice, and removing something never added
		if rec := e.do("DELETE", "/v1/me/favourites/25", e.tokA); rec.Code != 204 {
			t.Fatalf("%d", rec.Code)
		}
	}
	if rec := e.do("DELETE", "/v1/me/favourites/4", e.tokA); rec.Code != 204 {
		t.Fatalf("%d", rec.Code)
	}
	if l := e.list(t, e.tokA); len(l.Items) != 2 {
		t.Fatalf("%+v", l)
	}
	if l := e.list(t, e.tokB); l.Items == nil || len(l.Items) != 0 {
		t.Fatalf("empty list must be [] : %+v", l)
	}
}

func TestPut_UnknownAndHiddenPokemonAre404(t *testing.T) {
	e := newEnv(t)
	if rec := e.do("PUT", "/v1/me/favourites/999", e.tokA); rec.Code != 404 || !strings.Contains(rec.Body.String(), `"pokemon_not_found"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	e.put(t, e.tokA, 4)
	// charmander leaves the catalog: cannot be added any more, but stays listed for who has it.
	if err := e.db.ApplyCatalog(t.Context(), []db.CatalogItem{{ID: 1, Name: "bulbasaur"}}, e.clk.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if rec := e.do("PUT", "/v1/me/favourites/7", e.tokA); rec.Code != 404 {
		t.Fatalf("hidden: %d", rec.Code)
	}
	if l := e.list(t, e.tokA); len(l.Items) != 1 || l.Items[0].Pokemon.ID != 4 {
		t.Fatalf("%+v", l)
	}
}

func TestPut_InvalidIDAnd401(t *testing.T) {
	e := newEnv(t)
	for _, id := range []string{"0", "-1", "abc", "%2B4", "99999999999999999999"} {
		for _, m := range []string{"PUT", "DELETE"} {
			if rec := e.do(m, "/v1/me/favourites/"+id, e.tokA); rec.Code != 400 || !strings.Contains(rec.Body.String(), "invalid_parameter") {
				t.Errorf("%s %s: %d %s", m, id, rec.Code, rec.Body)
			}
		}
	}
	for _, m := range []string{"GET", "PUT", "DELETE"} {
		path := "/v1/me/favourites"
		if m != "GET" {
			path += "/1"
		}
		if rec := e.do(m, path, ""); rec.Code != 401 {
			t.Errorf("%s without token: %d", m, rec.Code)
		}
	}
}

func TestPut_LimitReachedIs409ButExistingStaysIdempotent(t *testing.T) {
	e := newEnv(t)
	e.svc.limit = 2
	e.put(t, e.tokA, 1)
	e.put(t, e.tokA, 4)
	rec := e.do("PUT", "/v1/me/favourites/7", e.tokA)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), `"favourite_limit_reached"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	e.put(t, e.tokA, 4) // already a favourite: still 204 at the limit
	e.put(t, e.tokB, 7) // the limit is per user
	if l := e.list(t, e.tokA); len(l.Items) != 2 {
		t.Fatalf("%+v", l)
	}
	if MaxFavourites != 2000 {
		t.Fatal("the documented limit is 2,000")
	}
}

func TestIsolationBetweenUsersAndCascadeOnUserDelete(t *testing.T) {
	e := newEnv(t)
	e.put(t, e.tokA, 1)
	e.put(t, e.tokB, 25)
	if l := e.list(t, e.tokA); len(l.Items) != 1 || l.Items[0].Pokemon.ID != 1 {
		t.Fatalf("A sees %+v", l)
	}
	if l := e.list(t, e.tokB); len(l.Items) != 1 || l.Items[0].Pokemon.ID != 25 {
		t.Fatalf("B sees %+v", l)
	}
	// B removing id 1 must not touch A's favourite.
	e.do("DELETE", "/v1/me/favourites/1", e.tokB)
	if l := e.list(t, e.tokA); len(l.Items) != 1 {
		t.Fatal("A lost a favourite because of B")
	}
	if ok, err := e.db.DeleteUser(t.Context(), "ua"); err != nil || !ok {
		t.Fatal(err)
	}
	var n int
	if err := e.db.Read.QueryRow(`SELECT COUNT(*) FROM favourites WHERE user_id='ua'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("favourites survived user deletion: %d %v", n, err)
	}
	if l := e.list(t, e.tokB); len(l.Items) != 1 {
		t.Fatal("B affected by A's deletion")
	}
	// A's access token is still unexpired: 401, never a foreign key 500.
	for _, c := range []struct{ method, path string }{{"GET", "/v1/me/favourites"}, {"PUT", "/v1/me/favourites/1"}, {"PUT", "/v1/me/favourites/999"}, {"DELETE", "/v1/me/favourites/1"}} {
		rec := e.do(c.method, c.path, e.tokA)
		if rec.Code != 401 || rec.Header().Get("WWW-Authenticate") != "Bearer" || !strings.Contains(rec.Body.String(), `"unauthorized"`) {
			t.Errorf("%s %s: %d %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
}
