package auth

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/server"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/text"
)

func decodeRefresh(t *testing.T, rec *httpRecorder) Session {
	t.Helper()
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	var res struct{ Session Session }
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	return res.Session
}

func sessionRow(t *testing.T, e *env) db.SessionInfo {
	t.Helper()
	rows, err := e.db.ListSessions(t.Context(), "u1")
	if err != nil || len(rows) != 1 {
		t.Fatalf("want one session, got %+v %v", rows, err)
	}
	return rows[0]
}

func TestRefresh_RotatesAndSlidesTheSession(t *testing.T) {
	e := newEnv(t)
	e.user(t, "u1", "a@x.io", "A")
	first := e.login(t, "u1", "Pixel")
	start := sessionRow(t, e)

	e.clk.Advance(time.Hour) // the access token is expired by now
	next := decodeRefresh(t, e.refresh(first.RefreshToken))
	now := e.clk.Now().UTC()
	if next.RefreshToken == first.RefreshToken || next.AccessToken == first.AccessToken ||
		next.AccessTokenExpiresAt != now.Add(DefaultAccessTokenTTL).Format(text.ISOLayout) ||
		next.RefreshTokenExpiresAt != now.Add(SessionTTL).Format(text.ISOLayout) {
		t.Fatalf("%+v", next)
	}
	r := sessionRow(t, e)
	if r.ID != start.ID || r.LastUsedAt != now.UnixMilli() || r.ExpiresAt != now.Add(SessionTTL).UnixMilli() || r.CreatedAt != start.CreatedAt {
		t.Fatalf("not slid: %+v", r)
	}
	if rec := e.do("GET", "/v1/me", next.AccessToken, ""); rec.Code != 200 {
		t.Fatalf("new access token: %d %s", rec.Code, rec.Body)
	}

	// Used regularly it never expires: 50 days later, then 50 more (> 60 from creation).
	token := next.RefreshToken
	for range 2 {
		e.clk.Advance(50 * 24 * time.Hour)
		token = decodeRefresh(t, e.refresh(token)).RefreshToken
	}
}

func TestRefresh_PreviousTokenWithin60SecondsStillWorks(t *testing.T) {
	e := newEnv(t)
	e.user(t, "u1", "a@x.io", "A")
	first := e.login(t, "u1", "")
	lost := decodeRefresh(t, e.refresh(first.RefreshToken))
	e.clk.Advance(RefreshReuseWindow)
	retry := decodeRefresh(t, e.refresh(first.RefreshToken))
	if retry.RefreshToken == lost.RefreshToken {
		t.Fatal("must rotate again")
	}
	decodeRefresh(t, e.refresh(retry.RefreshToken))
}

func TestRefresh_ReuseAfter60SecondsDeletesTheSession(t *testing.T) {
	e := newEnv(t)
	e.user(t, "u1", "a@x.io", "A")
	first := e.login(t, "u1", "")
	other := e.login(t, "u1", "")
	next := decodeRefresh(t, e.refresh(first.RefreshToken))
	e.clk.Advance(RefreshReuseWindow + time.Millisecond)
	rec := e.refresh(first.RefreshToken)
	if rec.Code != 401 || rec.Header().Get("WWW-Authenticate") != "Bearer" || !strings.Contains(rec.Body.String(), `"unauthorized"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := e.refresh(next.RefreshToken); rec.Code != 401 {
		t.Fatalf("the newest token must die with the session: %d", rec.Code)
	}
	sessionRow(t, e) // only the reused session is deleted
	decodeRefresh(t, e.refresh(other.RefreshToken))
}

func TestRefresh_Refusals(t *testing.T) {
	e := newEnv(t)
	e.user(t, "u1", "a@x.io", "A")
	s := e.login(t, "u1", "")
	for name, token := range map[string]string{"unknown": "junk", "access token": s.AccessToken, "too long": strings.Repeat("a", maxRefreshTokenLen+1)} {
		if rec := e.refresh(token); rec.Code != 401 {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	for _, body := range []string{"", "nope", "{}", refreshJSON("")} {
		if rec := e.do("POST", "/v1/auth/refresh", "", body); rec.Code != 400 || !strings.Contains(rec.Body.String(), `"invalid_body"`) {
			t.Errorf("%q: %d %s", body, rec.Code, rec.Body)
		}
	}
	p, err := e.svc.Authenticate(t.Context(), s.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	gone := e.login(t, "u1", "")
	if err := e.svc.DeleteSession(t.Context(), p, p.SessionID); err != nil {
		t.Fatal(err)
	}
	if rec := e.refresh(s.RefreshToken); rec.Code != 401 {
		t.Errorf("after deleting the session: %d", rec.Code)
	}
	e.clk.Advance(SessionTTL)
	if rec := e.refresh(gone.RefreshToken); rec.Code != 401 {
		t.Errorf("expired: %d", rec.Code)
	}
}

func TestRefresh_ConcurrentRequestsWithOneTokenBothSucceed(t *testing.T) {
	e := newEnv(t)
	e.user(t, "u1", "a@x.io", "A")
	s := e.login(t, "u1", "")
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := e.svc.Refresh(t.Context(), s.RefreshToken)
			errs <- err
		}()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
}

// brokenStore fails (or never rotates) on top of the real store.
type brokenStore struct {
	Store
	byHash, byPrev, rotate, del bool
	neverRotates                bool
}

var errBroken = errors.New("disk on fire")

func (b brokenStore) SessionByTokenHash(ctx context.Context, h []byte) (db.SessionRecord, bool, error) {
	if b.byHash {
		return db.SessionRecord{}, false, errBroken
	}
	return b.Store.SessionByTokenHash(ctx, h)
}

func (b brokenStore) SessionByPrevTokenHash(ctx context.Context, h []byte) (db.SessionRecord, bool, error) {
	if b.byPrev {
		return db.SessionRecord{}, false, errBroken
	}
	return b.Store.SessionByPrevTokenHash(ctx, h)
}

func (b brokenStore) RotateSession(ctx context.Context, r db.Rotation) (bool, error) {
	if b.rotate {
		return false, errBroken
	}
	if b.neverRotates {
		return false, nil
	}
	return b.Store.RotateSession(ctx, r)
}

func (b brokenStore) DeleteUserSession(ctx context.Context, u, id string) (bool, error) {
	if b.del {
		return false, errBroken
	}
	return b.Store.DeleteUserSession(ctx, u, id)
}

func TestRefresh_StoreFailuresAre500NeverLogout(t *testing.T) {
	e := newEnv(t)
	e.user(t, "u1", "a@x.io", "A")
	first := e.login(t, "u1", "")
	next := decodeRefresh(t, e.refresh(first.RefreshToken))
	e.clk.Advance(2 * RefreshReuseWindow)
	for name, c := range map[string]struct {
		store brokenStore
		token string
	}{
		"lookup":          {brokenStore{byHash: true}, next.RefreshToken},
		"previous lookup": {brokenStore{byPrev: true}, first.RefreshToken},
		"delete on reuse": {brokenStore{del: true}, first.RefreshToken},
		"rotate":          {brokenStore{rotate: true}, next.RefreshToken},
		"keeps changing":  {brokenStore{neverRotates: true}, next.RefreshToken},
	} {
		c.store.Store = e.db
		svc := NewService(c.store, testIssuer(t, e.clk), e.clk, quiet)
		broken := &env{h: server.NewHandler(quiet, e.db, NewHandler(svc, quiet).Register)}
		if rec := broken.refresh(c.token); rec.Code != 500 || !strings.Contains(rec.Body.String(), `"internal_error"`) {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	decodeRefresh(t, e.refresh(next.RefreshToken))
}
