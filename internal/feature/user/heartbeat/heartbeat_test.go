package heartbeat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/server"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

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

const id1 = "4f1c2b9e-7c1d-4a51-9d0e-3b8f0e2a6c11"

type env struct {
	db  *db.DB
	clk *fakeClock
	svc *Service
	h   http.Handler
	tok string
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
	tokens, err := auth.NewJWTIssuer([]auth.SigningKey{{ID: "k1", Secret: []byte("test-signing-key-0123456789abcdef")}}, "https://pokepoke.test", auth.DefaultAccessTokenTTL, clk)
	if err != nil {
		t.Fatal(err)
	}
	a := auth.NewService(d, tokens, clk, quiet)
	svc := NewService(d, clk)
	e := &env{db: d, clk: clk, svc: svc}
	e.h = server.NewHandler(quiet, d, NewHandler(svc, a, quiet).Register)
	if err := d.CreateUser(t.Context(), db.NewUser{ID: "ua", Email: "a@x.io", EmailVerified: true, DisplayName: "a", CreatedAt: clk.Now().UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	s, err := a.NewSession(t.Context(), "ua", "")
	if err != nil {
		t.Fatal(err)
	}
	e.tok = s.AccessToken
	return e
}

func body(over map[string]any) string {
	m := map[string]any{
		"installationId": id1, "platform": "android", "flavor": "dev", "appVersion": "1.5.0",
		"buildNumber": 501, "osVersion": "16", "deviceModel": "Pixel 9", "locale": "vi", "pushEnabled": true,
	}
	for k, v := range over {
		if v == nil {
			delete(m, k)
		} else {
			m[k] = v
		}
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func (e *env) post(raw, authz string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/v1/heartbeat", strings.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if authz != "" {
		req.Header.Set("Authorization", authz)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

type row struct {
	platform, flavor, appVersion, osVersion, model, locale string
	build, push, first, last                               int64
	user                                                   sql.NullString
}

func (e *env) row(t *testing.T, id string) (row, bool) {
	t.Helper()
	var r row
	err := e.db.Read.QueryRowContext(t.Context(), `SELECT platform, flavor, app_version, build_number, os_version,
		device_model, locale, push_enabled, user_id, first_seen_at, last_seen_at FROM client_installations WHERE installation_id = ?`, id).
		Scan(&r.platform, &r.flavor, &r.appVersion, &r.build, &r.osVersion, &r.model, &r.locale, &r.push, &r.user, &r.first, &r.last)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return r, true
}

func (e *env) count(t *testing.T) int {
	t.Helper()
	var n int
	if err := e.db.Read.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM client_installations`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestHeartbeat_ValidAnonymousStores204(t *testing.T) {
	e := newEnv(t)
	rec := e.post(body(nil), "")
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("status = %d body = %q", rec.Code, rec.Body.String())
	}
	r, ok := e.row(t, id1)
	if !ok || r.platform != "android" || r.flavor != "dev" || r.appVersion != "1.5.0" || r.build != 501 ||
		r.osVersion != "16" || r.model != "Pixel 9" || r.locale != "vi" || r.push != 1 || r.user.Valid ||
		r.first != 1_700_000_000_000 || r.last != r.first {
		t.Fatalf("row = %+v ok=%v", r, ok)
	}
}

func TestHeartbeat_InvalidFieldsReturn400WithFieldNames(t *testing.T) {
	long := func(n int) string { return strings.Repeat("a", n) }
	cases := []struct {
		name  string
		over  map[string]any
		field string
	}{
		{"missing installationId", map[string]any{"installationId": nil}, "installationId"},
		{"installationId not a uuid", map[string]any{"installationId": "abc"}, "installationId"},
		{"missing platform", map[string]any{"platform": nil}, "platform"},
		{"unknown platform", map[string]any{"platform": "windows"}, "platform"},
		{"missing flavor", map[string]any{"flavor": nil}, "flavor"},
		{"unknown flavor", map[string]any{"flavor": "beta"}, "flavor"},
		{"stg flavor is android only", map[string]any{"platform": "ios", "flavor": "stg"}, "flavor"},
		{"missing appVersion", map[string]any{"appVersion": nil}, "appVersion"},
		{"empty appVersion", map[string]any{"appVersion": "  "}, "appVersion"},
		{"appVersion too long", map[string]any{"appVersion": long(33)}, "appVersion"},
		{"missing buildNumber", map[string]any{"buildNumber": nil}, "buildNumber"},
		{"negative buildNumber", map[string]any{"buildNumber": -1}, "buildNumber"},
		{"osVersion too long", map[string]any{"osVersion": long(33)}, "osVersion"},
		{"missing osVersion", map[string]any{"osVersion": nil}, "osVersion"},
		{"deviceModel too long", map[string]any{"deviceModel": long(65)}, "deviceModel"},
		{"missing deviceModel", map[string]any{"deviceModel": nil}, "deviceModel"},
		{"unknown locale", map[string]any{"locale": "fr"}, "locale"},
		{"missing locale", map[string]any{"locale": nil}, "locale"},
		{"missing pushEnabled", map[string]any{"pushEnabled": nil}, "pushEnabled"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			rec := e.post(body(tc.over), "")
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", rec.Code)
			}
			var eb struct {
				Error struct {
					Code   string   `json:"code"`
					Fields []string `json:"fields"`
				} `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &eb); err != nil {
				t.Fatal(err)
			}
			if eb.Error.Code != "invalid_body" || !slices.Contains(eb.Error.Fields, tc.field) {
				t.Fatalf("error = %+v, want invalid_body with field %s", eb.Error, tc.field)
			}
			if e.count(t) != 0 {
				t.Fatal("invalid heartbeat must not be stored")
			}
		})
	}
}

func TestHeartbeat_WrongTypesAndBrokenJSONReturn400(t *testing.T) {
	e := newEnv(t)
	for _, raw := range []string{"", "{", "[]", body(map[string]any{"buildNumber": "501"}), body(map[string]any{"pushEnabled": "yes"}), body(map[string]any{"buildNumber": 1.5})} {
		if rec := e.post(raw, ""); rec.Code != http.StatusBadRequest {
			t.Errorf("body %q: status = %d, want 400", raw, rec.Code)
		}
	}
}

func TestHeartbeat_BoundaryValuesAccepted(t *testing.T) {
	e := newEnv(t)
	over := map[string]any{
		"appVersion": strings.Repeat("v", 32), "deviceModel": strings.Repeat("é", 64), "buildNumber": 0,
		"platform": "ios", "flavor": "prod", "installationId": strings.ToUpper(id1), "pushEnabled": false,
	}
	if rec := e.post(body(over), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	r, ok := e.row(t, id1) // stored lower-case
	if !ok || r.platform != "ios" || r.push != 0 || r.build != 0 {
		t.Fatalf("row = %+v ok=%v", r, ok)
	}
}

func TestHeartbeat_ValidBearerAttachesUser(t *testing.T) {
	e := newEnv(t)
	if rec := e.post(body(nil), "Bearer "+e.tok); rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d", rec.Code)
	}
	if r, _ := e.row(t, id1); r.user.String != "ua" {
		t.Fatalf("user_id = %+v, want ua", r.user)
	}
}

func TestHeartbeat_BadOrExpiredBearerIsAnonymousNot401(t *testing.T) {
	e := newEnv(t)
	for _, authz := range []string{"Bearer not-a-token", "Bearer ", "Basic abc", "Bearer " + strings.Repeat("x", 5000)} {
		rec := e.post(body(nil), authz)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("authz %.20q: status = %d, want 204", authz, rec.Code)
		}
		if r, ok := e.row(t, id1); !ok || r.user.Valid {
			t.Fatalf("authz %.20q: row = %+v ok=%v, want anonymous", authz, r, ok)
		}
	}
	e.clk.Advance(time.Hour) // the access token has expired
	if rec := e.post(body(nil), "Bearer "+e.tok); rec.Code != http.StatusNoContent {
		t.Fatalf("expired token: status = %d, want 204", rec.Code)
	}
	if r, _ := e.row(t, id1); r.user.Valid {
		t.Fatalf("expired token attached user %+v", r.user)
	}
}

func TestHeartbeat_UpsertByInstallationIDKeepsFirstSeen(t *testing.T) {
	e := newEnv(t)
	e.post(body(nil), "Bearer "+e.tok)
	first, _ := e.row(t, id1)
	e.clk.Advance(time.Hour)
	rec := e.post(body(map[string]any{"appVersion": "1.6.0", "buildNumber": 600, "osVersion": "17", "deviceModel": "Pixel 10", "locale": "en", "pushEnabled": false}), "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d", rec.Code)
	}
	if e.count(t) != 1 {
		t.Fatalf("rows = %d, want 1", e.count(t))
	}
	r, _ := e.row(t, id1)
	if r.first != first.first || r.last != first.last+int64(time.Hour/time.Millisecond) {
		t.Fatalf("first/last = %d/%d, want %d kept / +1h", r.first, r.last, first.first)
	}
	if r.appVersion != "1.6.0" || r.build != 600 || r.osVersion != "17" || r.model != "Pixel 10" || r.locale != "en" || r.push != 0 {
		t.Fatalf("not updated: %+v", r)
	}
	if r.user.Valid {
		t.Fatalf("anonymous heartbeat (after sign-out) must clear user_id, got %+v", r.user)
	}
	// A different installation is a different row.
	e.post(body(map[string]any{"installationId": "11111111-2222-4333-8444-555555555555"}), "")
	if e.count(t) != 2 {
		t.Fatalf("rows = %d, want 2", e.count(t))
	}
}

func TestHeartbeat_DeletingUserNullsUserID(t *testing.T) {
	e := newEnv(t)
	e.post(body(nil), "Bearer "+e.tok)
	if ok, err := e.db.DeleteUser(t.Context(), "ua"); err != nil || !ok {
		t.Fatalf("delete user: ok=%v err=%v", ok, err)
	}
	r, ok := e.row(t, id1)
	if !ok || r.user.Valid {
		t.Fatalf("row = %+v ok=%v, want kept with NULL user_id", r, ok)
	}
}

func TestHeartbeat_ValidTokenOfDeletedUserIsAnonymous204(t *testing.T) {
	e := newEnv(t)
	if ok, err := e.db.DeleteUser(t.Context(), "ua"); err != nil || !ok {
		t.Fatalf("delete user: ok=%v err=%v", ok, err)
	}
	for range 2 { // insert, then update
		if rec := e.post(body(nil), "Bearer "+e.tok); rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d %s", rec.Code, rec.Body)
		}
	}
	if r, ok := e.row(t, id1); !ok || r.user.Valid {
		t.Fatalf("row = %+v ok=%v, want anonymous", r, ok)
	}
}

func TestService_CleanupDeletesOnlyInstallationsSilentOver90Days(t *testing.T) {
	e := newEnv(t)
	old, edge, fresh := id1, "11111111-2222-4333-8444-555555555555", "99999999-2222-4333-8444-555555555555"
	e.post(body(map[string]any{"installationId": old}), "")
	e.clk.Advance(10 * 24 * time.Hour)
	e.post(body(map[string]any{"installationId": edge}), "")
	e.clk.Advance(80*24*time.Hour + time.Hour)
	e.post(body(map[string]any{"installationId": fresh}), "")
	e.clk.Advance(10*24*time.Hour - time.Hour) // now = t0 + 100d: old silent 100d, edge exactly 90d, fresh 9d23h
	n, err := e.svc.CleanupExpired(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := e.row(t, old); ok {
		t.Fatal("installation silent for 100 days must be deleted")
	}
	if _, ok := e.row(t, edge); !ok {
		t.Fatal("installation silent for exactly 90 days is kept")
	}
	if _, ok := e.row(t, fresh); !ok {
		t.Fatal("recent installation must be kept")
	}
	if n != 1 {
		t.Fatalf("deleted = %d, want 1", n)
	}
}

type failingStore struct{ Store }

func (failingStore) UpsertInstallation(context.Context, db.Installation, int64) error {
	return io.ErrUnexpectedEOF
}
func (failingStore) DeleteInstallationsSeenBefore(context.Context, int64) (int64, error) {
	return 0, io.ErrUnexpectedEOF
}

type brokenAuth struct{}

func (brokenAuth) Authenticate(context.Context, string) (auth.Principal, error) {
	return auth.Principal{}, io.ErrUnexpectedEOF
}

func TestHeartbeat_StoreErrorIs500AndAuthBackendErrorIsAnonymous(t *testing.T) {
	clk := &fakeClock{t: time.UnixMilli(1)}
	h := server.NewHandler(quiet, nil, NewHandler(NewService(failingStore{}, clk), brokenAuth{}, quiet).Register)
	req := httptest.NewRequest(http.MethodPost, "/v1/heartbeat", strings.NewReader(body(nil)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if _, err := (NewService(failingStore{}, clk)).CleanupExpired(t.Context()); err == nil {
		t.Fatal("cleanup must report store errors")
	}

	// Auth backend failure must not fail the heartbeat itself.
	e := newEnv(t)
	h = server.NewHandler(quiet, e.db, NewHandler(e.svc, brokenAuth{}, quiet).Register)
	req = httptest.NewRequest(http.MethodPost, "/v1/heartbeat", strings.NewReader(body(nil)))
	req.Header.Set("Authorization", "Bearer abc")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
}
