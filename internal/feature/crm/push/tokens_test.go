package push_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/push"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

const install = "0194a0b1-3c5d-7a10-8b1e-2f3a4b5c6d7e"

// stepClock moves a millisecond per reading, so registrations have an order.
type stepClock struct{ t time.Time }

func (c *stepClock) Now() time.Time { c.t = c.t.Add(time.Millisecond); return c.t }

// fakeAuth takes "<user> <session>" as the token.
type fakeAuth struct{}

func (fakeAuth) Authenticate(_ context.Context, token string) (auth.Principal, error) {
	user, session, ok := strings.Cut(token, ".")
	if !ok {
		return auth.Principal{}, auth.ErrUnauthorized
	}
	return auth.Principal{UserID: user, SessionID: session}, nil
}

type tokenEnv struct {
	t  *testing.T
	db *db.DB
	h  *http.ServeMux
}

func newTokenEnv(t *testing.T) *tokenEnv {
	t.Helper()
	d, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	e := &tokenEnv{t: t, db: d, h: http.NewServeMux()}
	push.NewHandler(push.NewTokens(d, &stepClock{t: time.Now()}), fakeAuth{}, slog.New(slog.NewTextHandler(io.Discard, nil))).Register(e.h)
	return e
}

func (e *tokenEnv) session(user, session string) {
	e.t.Helper()
	if _, err := e.db.Write.ExecContext(e.t.Context(), "INSERT OR IGNORE INTO users (id, email, display_name, created_at) VALUES (?, ?, 'x', 0)", user, user+"@example.com"); err != nil {
		e.t.Fatal(err)
	}
	if err := e.db.CreateSession(e.t.Context(), db.NewSession{ID: session, UserID: user, TokenHash: []byte("hash-" + session),
		Now: 1, ExpiresAt: time.Now().Add(time.Hour).UnixMilli()}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *tokenEnv) call(method, bearer, installation, header, platform, body string) int {
	e.t.Helper()
	req := httptest.NewRequest(method, "/v1/me/devices/"+installation+"/push-token", strings.NewReader(body))
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	req.Header.Set("X-Installation-Id", header)
	req.Header.Set("X-App-Platform", platform)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec.Code
}

func (e *tokenEnv) put(bearer, installation, token string) int {
	return e.call(http.MethodPut, bearer, installation, installation, "android", `{"token":"`+token+`"}`)
}

// rows is "user=token" of every registration.
func (e *tokenEnv) rows() string {
	e.t.Helper()
	var s string
	err := e.db.Read.QueryRowContext(e.t.Context(), "SELECT COALESCE(group_concat(user_id || '=' || token, ',' ORDER BY user_id, token), '') FROM device_tokens").Scan(&s)
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

func TestTokens_OneUserPerDeviceAndOneDevicePerToken(t *testing.T) {
	e := newTokenEnv(t)
	e.session("ash", "s1")
	e.session("misty", "s2")
	other := uuid.NewString()
	for _, c := range []struct{ bearer, install, token, want string }{
		{"ash.s1", install, "t1", "ash=t1"},
		{"ash.s1", install, "t2", "ash=t2"},
		{"misty.s2", install, "t2", "misty=t2"}, // another user on the same phone
		{"ash.s1", other, "t2", "ash=t2"},       // the token shows up elsewhere
	} {
		if code := e.put(c.bearer, c.install, c.token); code != http.StatusNoContent || e.rows() != c.want {
			t.Fatal(c, code, e.rows())
		}
	}
	// Only the owner removes it.
	if code := e.call(http.MethodDelete, "misty.s2", other, other, "android", ""); code != http.StatusNoContent || e.rows() != "ash=t2" {
		t.Fatal(code, e.rows())
	}
	if code := e.call(http.MethodDelete, "ash.s1", other, other, "android", ""); code != http.StatusNoContent || e.rows() != "" {
		t.Fatal(code, e.rows())
	}
}

func TestTokens_Validation(t *testing.T) {
	e := newTokenEnv(t)
	e.session("ash", "s1")
	for name, c := range map[string]struct {
		bearer, install, header, platform, body string
		want                                    int
	}{
		"no login":      {"", install, install, "android", `{"token":"t"}`, 401},
		"session gone":  {"ash.gone", install, install, "android", `{"token":"t"}`, 401},
		"other install": {"ash.s1", install, uuid.NewString(), "android", `{"token":"t"}`, 400},
		"not a uuid":    {"ash.s1", "abc", "abc", "android", `{"token":"t"}`, 400},
		"ios":           {"ash.s1", install, install, "ios", `{"token":"t"}`, 400},
		"empty":         {"ash.s1", install, install, "android", `{"token":""}`, 400},
		"spaces":        {"ash.s1", install, install, "android", `{"token":"a b"}`, 400},
		"too long":      {"ash.s1", install, install, "android", `{"token":"` + strings.Repeat("a", 4097) + `"}`, 400},
		"not json":      {"ash.s1", install, install, "android", `x`, 400},
	} {
		if code := e.call(http.MethodPut, c.bearer, c.install, c.header, c.platform, c.body); code != c.want || e.rows() != "" {
			t.Error(name, code)
		}
	}
}

func TestTokens_AtMostTenPerUser(t *testing.T) {
	e := newTokenEnv(t)
	e.session("ash", "s1")
	for i := range 12 {
		e.put("ash.s1", uuid.NewString(), "t"+strconv.Itoa(i))
	}
	if n := strings.Count(e.rows(), "ash="); n != 10 || strings.Contains(e.rows(), "=t0,") {
		t.Fatal(n, e.rows())
	}
}

func TestTokens_GoWithTheirSession(t *testing.T) {
	for name, end := range map[string]func(e *tokenEnv) error{
		"logout and refresh reuse": func(e *tokenEnv) error { return e.db.DeleteSessionByRefreshHash(e.t.Context(), []byte("hash-s1")) },
		"revoked": func(e *tokenEnv) error {
			_, err := e.db.DeleteUserSession(e.t.Context(), "ash", "s1")
			return err
		},
		"expired": func(e *tokenEnv) error {
			_, err := e.db.DeleteExpiredSessions(e.t.Context(), time.Now().Add(2*time.Hour).UnixMilli())
			return err
		},
		"account deleted": func(e *tokenEnv) error {
			_, err := e.db.DeleteUser(e.t.Context(), "ash")
			return err
		},
	} {
		e := newTokenEnv(t)
		e.session("ash", "s1")
		e.put("ash.s1", install, "t1")
		if err := end(e); err != nil || e.rows() != "" {
			t.Error(name, err, e.rows())
		}
	}
}
