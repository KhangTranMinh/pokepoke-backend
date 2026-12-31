package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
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

type env struct {
	db  *db.DB
	clk *fakeClock
	svc *Service
	h   http.Handler
	log *bytes.Buffer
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
	buf := &bytes.Buffer{}
	logger := slog.New(slog.NewJSONHandler(&syncWriter{w: buf}, &slog.HandlerOptions{Level: slog.LevelDebug}))
	clk := &fakeClock{t: time.UnixMilli(1_700_000_000_000)}
	svc := NewService(d, testIssuer(t, clk), clk, logger)
	return &env{db: d, clk: clk, svc: svc, log: buf, h: server.NewHandler(logger, d, NewHandler(svc, logger).Register)}
}

type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

func (e *env) user(t *testing.T, id, email, name string) {
	t.Helper()
	if err := e.db.CreateUser(t.Context(), db.NewUser{ID: id, Email: email, EmailVerified: true, DisplayName: name, CreatedAt: e.clk.Now().UnixMilli()}); err != nil {
		t.Fatal(err)
	}
}

const testIss = "https://pokepoke.test"

// testSecret is a fixed fake signing key.
var testSecret = []byte("test-signing-key-0123456789abcdef")

func testIssuer(t *testing.T, clk *fakeClock) *JWTIssuer {
	t.Helper()
	i, err := NewJWTIssuer([]SigningKey{{ID: "k1", Secret: testSecret}}, testIss, DefaultAccessTokenTTL, clk)
	if err != nil {
		t.Fatal(err)
	}
	return i
}

func (e *env) login(t *testing.T, userID, device string) Session {
	t.Helper()
	s, err := e.svc.NewSession(t.Context(), userID, device)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// session logs in and returns the access token.
func (e *env) session(t *testing.T, userID, device string) string {
	t.Helper()
	return e.login(t, userID, device).AccessToken
}

func refreshJSON(token string) string { return `{"refreshToken":"` + token + `"}` }

// refresh calls POST /v1/auth/refresh.
func (e *env) refresh(token string) *httpRecorder {
	return e.do("POST", "/v1/auth/refresh", "", refreshJSON(token))
}

func (e *env) do(method, path, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

type httpRecorder = httptest.ResponseRecorder

// e0 is the fake clock's start time (use before an env exists).
func e0() time.Time { return time.UnixMilli(1_700_000_000_000) }

// doH is do with extra header pairs; the token may be empty.
func (e *env) doH(method, path, token, body string, hdr ...string) *httpRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func TestMe_ValidWrongExpiredAndLoggedOutTokens(t *testing.T) {
	e := newEnv(t)
	e.user(t, "u1", "ash@example.com", "Ash")
	tok := e.session(t, "u1", "Pixel")

	rec := e.do("GET", "/v1/me", tok, "")
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %v", rec.Code, rec.Header())
	}
	var u UserView
	if err := json.Unmarshal(rec.Body.Bytes(), &u); err != nil {
		t.Fatal(err)
	}
	if u.ID != "u1" || u.Email != "ash@example.com" || !u.EmailVerified || u.HasPassword || u.TwoFactor || u.DisplayName != "Ash" || u.CreatedAt != "2023-11-14T22:13:20Z" || u.LinkedProviders == nil {
		t.Fatalf("%+v", u)
	}

	for name, token := range map[string]string{"none": "", "wrong": "nope", "too long": strings.Repeat("a", 500), "other": tok + "x"} {
		rec := e.do("GET", "/v1/me", token, "")
		if rec.Code != 401 || rec.Header().Get("WWW-Authenticate") != "Bearer" || !strings.Contains(rec.Body.String(), `"unauthorized"`) {
			t.Errorf("%s: %d %v %s", name, rec.Code, rec.Header(), rec.Body)
		}
	}
	// Basic auth scheme is not a bearer token.
	req := httptest.NewRequest(http.MethodGet, "/v1/me", nil)
	req.Header.Set("Authorization", "Basic "+tok)
	rec = httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Errorf("basic: %d", rec.Code)
	}

	e.clk.Advance(DefaultAccessTokenTTL + tokenLeeway + time.Second)
	rec = e.do("GET", "/v1/me", tok, "")
	if rec.Code != 401 || rec.Header().Get("WWW-Authenticate") != "Bearer" || !strings.Contains(rec.Body.String(), `"token_expired"`) {
		t.Fatalf("expired: %d %s", rec.Code, rec.Body)
	}
}

func TestLogout_DeletesSessionByRefreshTokenWithoutBearer(t *testing.T) {
	e := newEnv(t)
	e.user(t, "u1", "a@x.io", "A")
	s := e.login(t, "u1", "")
	e.clk.Advance(time.Hour) // the access token is long expired
	if rec := e.do("POST", "/v1/auth/logout", "", refreshJSON(s.RefreshToken)); rec.Code != 204 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("logout: %d", rec.Code)
	}
	if rec := e.refresh(s.RefreshToken); rec.Code != 401 {
		t.Fatalf("after logout: %d %s", rec.Code, rec.Body)
	}
	// The previous refresh token (lost response) logs the session out too.
	s = e.login(t, "u1", "")
	next := decodeRefresh(t, e.refresh(s.RefreshToken))
	e.do("POST", "/v1/auth/logout", "", refreshJSON(s.RefreshToken))
	if rec := e.refresh(next.RefreshToken); rec.Code != 401 {
		t.Fatalf("after logout with the previous token: %d", rec.Code)
	}
}

func TestLogout_UnknownOrMissingTokenStill204(t *testing.T) {
	e := newEnv(t)
	e.user(t, "u1", "a@x.io", "A")
	s := e.login(t, "u1", "")
	for _, body := range []string{"", "{}", "not json", refreshJSON("garbage"), refreshJSON(strings.Repeat("z", 300)), refreshJSON(s.AccessToken)} {
		if rec := e.do("POST", "/v1/auth/logout", "", body); rec.Code != 204 {
			t.Errorf("%.40q: %d", body, rec.Code)
		}
	}
	// A Bearer header alone no longer logs out.
	e.do("POST", "/v1/auth/logout", s.RefreshToken, "")
	if rec := e.refresh(s.RefreshToken); rec.Code != 200 {
		t.Fatalf("session must survive: %d", rec.Code)
	}
}

func TestSessions_ListMarksCurrentAndDeleteRules(t *testing.T) {
	e := newEnv(t)
	e.user(t, "u1", "a@x.io", "A")
	e.user(t, "u2", "b@x.io", "B")
	cur := e.session(t, "u1", "Pixel 8")
	e.clk.Advance(time.Minute)
	otherPair := e.login(t, "u1", "")
	other := otherPair.AccessToken
	foreign := e.session(t, "u2", "iPad")

	rec := e.do("GET", "/v1/me/sessions", cur, "")
	var res struct{ Items []SessionView }
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil || rec.Code != 200 || len(res.Items) != 2 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var currents int
	var named *SessionView
	for i, it := range res.Items {
		if it.Current {
			currents++
		}
		if it.DeviceName != nil {
			named = &res.Items[i]
		}
	}
	if currents != 1 || named == nil || *named.DeviceName != "Pixel 8" || !named.Current {
		t.Fatalf("%+v", res.Items)
	}

	// Someone else's session (and unknown ids) -> 404, and the foreign session survives.
	fp, _ := e.svc.Authenticate(t.Context(), foreign)
	for _, id := range []string{fp.SessionID, "nope"} {
		if rec := e.do("DELETE", "/v1/me/sessions/"+id, cur, ""); rec.Code != 404 || !strings.Contains(rec.Body.String(), `"not_found"`) {
			t.Fatalf("%s: %d %s", id, rec.Code, rec.Body)
		}
	}
	if rec := e.do("GET", "/v1/me", foreign, ""); rec.Code != 200 {
		t.Fatal("foreign session must survive")
	}

	op, _ := e.svc.Authenticate(t.Context(), other)
	if rec := e.do("DELETE", "/v1/me/sessions/"+op.SessionID, cur, ""); rec.Code != 204 {
		t.Fatalf("%d", rec.Code)
	}
	// Its refresh token is dead; the access token lives until it expires.
	if rec := e.refresh(otherPair.RefreshToken); rec.Code != 401 {
		t.Fatal("deleted session can still refresh")
	}
	if rec := e.do("GET", "/v1/me", other, ""); rec.Code != 200 {
		t.Fatalf("access token must stay valid until exp: %d", rec.Code)
	}
	// Deleting the current session = logout.
	cp, _ := e.svc.Authenticate(t.Context(), cur)
	if rec := e.do("DELETE", "/v1/me/sessions/"+cp.SessionID, cur, ""); rec.Code != 204 {
		t.Fatalf("%d", rec.Code)
	}
	if rec := e.do("GET", "/v1/me/sessions", cur, ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("no sessions left: %d %s", rec.Code, rec.Body)
	}
}

func TestPatchMe_DisplayNameValidation(t *testing.T) {
	e := newEnv(t)
	e.user(t, "u1", "a@x.io", "A")
	tok := e.session(t, "u1", "")
	ok := func(body, want string) {
		t.Helper()
		rec := e.do("PATCH", "/v1/me", tok, body)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"displayName":"`+want+`"`) {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
	ok(`{"displayName":"  Ash Ketchum  "}`, "Ash Ketchum")
	ok(`{"displayName":"`+strings.Repeat("é", 50)+`"}`, strings.Repeat("é", 50))
	for _, body := range []string{`{"displayName":""}`, `{"displayName":"   "}`, `{"displayName":"` + strings.Repeat("a", 51) + `"}`, `{}`} {
		rec := e.do("PATCH", "/v1/me", tok, body)
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), "invalid_display_name") {
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
	if rec := e.do("PATCH", "/v1/me", tok, `{bad`); rec.Code != 400 || !strings.Contains(rec.Body.String(), "invalid_body") {
		t.Errorf("bad json: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("PATCH", "/v1/me", "", `{"displayName":"x"}`); rec.Code != 401 {
		t.Errorf("no token: %d", rec.Code)
	}
}

func TestDeletedUserWithLiveTokenIs401(t *testing.T) {
	e := googleEnv(t, map[string]GoogleClaims{"fresh": claims("s", "a@x.io", "A", e0())})
	e.user(t, "u1", "a@x.io", "A")
	pair := e.login(t, "u1", "")
	tok := pair.AccessToken
	if ok, err := e.db.DeleteUser(t.Context(), "u1"); err != nil || !ok {
		t.Fatal(err)
	}
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/v1/me", ""},
		{"PATCH", "/v1/me", `{"displayName":"x"}`},
		{"DELETE", "/v1/me", `{"reauth":{"googleIdToken":"fresh"}}`},
		{"DELETE", "/v1/me", `{"reauth":{"googleIdToken":""}}`},
		{"GET", "/v1/me/sessions", ""},
		{"DELETE", "/v1/me/sessions/nope", ""},
	} {
		rec := e.do(c.method, c.path, tok, c.body)
		if rec.Code != 401 || rec.Header().Get("WWW-Authenticate") != "Bearer" || !strings.Contains(rec.Body.String(), `"unauthorized"`) {
			t.Errorf("%s %s: %d %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
	if rec := e.refresh(pair.RefreshToken); rec.Code != 401 {
		t.Errorf("refresh: %d", rec.Code)
	}
}

func TestLogsNeverContainTokensOrKeys(t *testing.T) {
	e := newEnv(t)
	e.user(t, "u1", "a@x.io", "A")
	s := e.login(t, "u1", "")
	e.do("GET", "/v1/me", s.AccessToken, "")
	e.do("GET", "/v1/me", "bad-token-value", "")
	next := decodeRefresh(t, e.refresh(s.RefreshToken))
	e.clk.Advance(2 * RefreshReuseWindow)
	e.refresh(s.RefreshToken) // reuse: logged, without the token
	e.refresh("bad-refresh-value")
	e.do("POST", "/v1/auth/logout", "", refreshJSON(next.RefreshToken))
	e.clk.Advance(time.Hour)
	e.do("GET", "/v1/me", next.AccessToken, "")
	logs := e.log.String()
	if !strings.Contains(logs, "refresh token reused") {
		t.Fatalf("reuse must be logged:\n%s", logs)
	}
	for _, secret := range []string{s.AccessToken, s.RefreshToken, next.AccessToken, next.RefreshToken, "bad-token-value", "bad-refresh-value", string(testSecret)} {
		if strings.Contains(logs, secret) {
			t.Fatalf("logs leak a secret:\n%s", logs)
		}
	}
	if strings.Contains(strings.ToLower(logs), "authorization") {
		t.Fatalf("logs name the header:\n%s", logs)
	}
}

func TestRateLimitIntegration_AuthRoutesGet429(t *testing.T) {
	e := newEnv(t)
	limiter := &httpx.RateLimiter{Clock: e.clk}
	h := server.NewHandlerWith(quiet, e.db, []func(http.Handler) http.Handler{limiter.Middleware}, NewHandler(e.svc, quiet).Register)
	var last *httptest.ResponseRecorder
	for range httpx.AuthPerMinute + 1 {
		req := httptest.NewRequest(http.MethodPost, "/v1/auth/refresh", nil)
		req.RemoteAddr = "5.5.5.5:1"
		last = httptest.NewRecorder()
		h.ServeHTTP(last, req)
	}
	if last.Code != 429 || last.Header().Get("Retry-After") == "" {
		t.Fatalf("%d %v", last.Code, last.Header())
	}
}

func TestSessionDeviceNameIsTrimmedAndTruncated(t *testing.T) {
	e := newEnv(t)
	e.user(t, "u1", "a@x.io", "A")
	tok := e.session(t, "u1", "  "+strings.Repeat("d", 300)+"  ")
	rec := e.do("GET", "/v1/me/sessions", tok, "")
	if !strings.Contains(rec.Body.String(), `"`+strings.Repeat("d", 100)+`"`) || strings.Contains(rec.Body.String(), strings.Repeat("d", 101)) {
		t.Fatal(rec.Body.String())
	}
}

func TestCleanupJob_DeletesExpiredSessionsAndStops(t *testing.T) {
	e := newEnv(t)
	e.user(t, "u1", "a@x.io", "A")
	e.login(t, "u1", "")
	e.clk.Advance(SessionTTL + time.Hour)
	fresh := e.login(t, "u1", "")

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		(&CleanupJob{Cleaner: e.svc, Interval: 5 * time.Millisecond, Log: quiet}).Run(ctx)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		rows, _ := e.db.ListSessions(t.Context(), "u1")
		if len(rows) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("expired session not deleted")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := e.svc.Refresh(t.Context(), fresh.RefreshToken); err != nil {
		t.Fatalf("fresh session was deleted: %v", err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("job did not stop")
	}
}

type failingCleaner struct{}

func (failingCleaner) CleanupExpired(context.Context) (int64, error) { return 0, io.ErrUnexpectedEOF }

func TestCleanupJob_ErrorIsLoggedAndRetriedNextTick(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	(&CleanupJob{Cleaner: failingCleaner{}, Interval: 10 * time.Millisecond, Log: quiet}).Run(ctx)
}

type countingCleaner struct{ calls chan struct{} }

func (c countingCleaner) CleanupExpired(context.Context) (int64, error) {
	select {
	case c.calls <- struct{}{}:
	default:
	}
	return 1, nil
}

func TestCleanupJob_RunsExtraCleanups(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	extra := countingCleaner{calls: make(chan struct{}, 1)}
	(&CleanupJob{
		Cleaner: failingCleaner{}, Extra: []ExtraCleanup{{Name: "x", Cleaner: failingCleaner{}}, {Name: "y", Cleaner: extra}},
		Interval: 10 * time.Millisecond, Log: quiet,
	}).Run(ctx)
	select {
	case <-extra.calls:
	default:
		t.Fatal("extra cleanup did not run (a failing earlier one must not stop it)")
	}
}

type fakeStatusClock struct{ t time.Time }

func (c fakeStatusClock) Now() time.Time { return c.t }

func TestCleanupJob_ReportsRunAndJoinedErrorsToStatus(t *testing.T) {
	reg := jobstatus.NewRegistry(fakeStatusClock{t: time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		(&CleanupJob{
			Cleaner: failingCleaner{}, Extra: []ExtraCleanup{{Name: "heartbeat", Cleaner: failingCleaner{}}},
			Interval: time.Hour, Log: quiet, Status: reg,
		}).Run(ctx)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if s := reg.Snapshot(); len(s) == 1 && s[0].Runs == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("cleanup run was not reported")
		}
		time.Sleep(2 * time.Millisecond)
	}
	cancel()
	<-done
	j := reg.Snapshot()[0]
	if j.Name != JobName || !strings.Contains(j.LastError, "session cleanup") || !strings.Contains(j.LastError, "heartbeat cleanup") {
		t.Fatalf("job = %+v", j)
	}
	if j.NextRun.IsZero() {
		t.Fatal("next run not recorded")
	}
}
