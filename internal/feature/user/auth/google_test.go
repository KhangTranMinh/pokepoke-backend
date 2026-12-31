package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"google.golang.org/api/idtoken"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/text"
)

// fakeVerifier maps an ID token string to claims; unknown tokens are invalid.
type fakeVerifier struct{ tokens map[string]GoogleClaims }

func (f fakeVerifier) Verify(_ context.Context, tok string) (GoogleClaims, error) {
	c, ok := f.tokens[tok]
	if !ok {
		return GoogleClaims{}, fmt.Errorf("%w: unknown token", ErrInvalidGoogleToken)
	}
	return c, nil
}

func googleEnv(t *testing.T, tokens map[string]GoogleClaims) *env {
	t.Helper()
	e := newEnv(t)
	e.svc.EnableGoogle(fakeVerifier{tokens}, e.db)
	return e
}

func (e *env) google(token, device string) *httpRecorder {
	return e.doH("POST", "/v1/auth/google", "", `{"idToken":"`+token+`"}`, "X-Device-Name", device)
}

func claims(sub, email, name string, iat time.Time) GoogleClaims {
	return GoogleClaims{Subject: sub, Email: email, EmailVerified: true, Name: name, IssuedAt: iat}
}

func decodeLogin(t *testing.T, rec *httpRecorder) LoginResult {
	t.Helper()
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var res LoginResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	return res
}

func TestGoogleLogin_NewUserIsCreatedVerifiedWithoutPasswordAndGetsSession(t *testing.T) {
	e := googleEnv(t, map[string]GoogleClaims{"tok": claims("sub-1", "Ash@Example.com", "Ash Ketchum", e0())})
	rec := e.google("tok", "Pixel 8")
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("login responses must be no-store")
	}
	res := decodeLogin(t, rec)
	sess := res.Session
	now := e.clk.Now().UTC()
	if res.Status != "authenticated" || sess.RefreshToken == "" || strings.Count(sess.AccessToken, ".") != 2 ||
		sess.AccessTokenExpiresAt != now.Add(DefaultAccessTokenTTL).Format(text.ISOLayout) ||
		sess.RefreshTokenExpiresAt != now.Add(SessionTTL).Format(text.ISOLayout) {
		t.Fatalf("%+v", res)
	}
	u := res.User
	if u.Email != "ash@example.com" || !u.EmailVerified || u.HasPassword || u.DisplayName != "Ash Ketchum" || len(u.LinkedProviders) != 1 || u.LinkedProviders[0] != "google" {
		t.Fatalf("%+v", u)
	}
	// The token works, and the device name was stored.
	me := e.do("GET", "/v1/me", res.Session.AccessToken, "")
	if me.Code != 200 || !strings.Contains(e.do("GET", "/v1/me/sessions", res.Session.AccessToken, "").Body.String(), `"Pixel 8"`) {
		t.Fatalf("%d", me.Code)
	}
}

func TestGoogleLogin_ExistingIdentityReusesUserAndNeverCreatesAnother(t *testing.T) {
	e := googleEnv(t, map[string]GoogleClaims{"tok": claims("sub-1", "ash@example.com", "Ash", e0())})
	first := decodeLogin(t, e.google("tok", ""))
	// Same Google account, different name and email claim: still the same user.
	e.svc.EnableGoogle(fakeVerifier{map[string]GoogleClaims{"tok2": claims("sub-1", "renamed@example.com", "Other", e0())}}, e.db)
	second := decodeLogin(t, e.google("tok2", ""))
	if first.User.ID != second.User.ID || second.User.DisplayName != "Ash" || second.Session.RefreshToken == first.Session.RefreshToken {
		t.Fatalf("%+v / %+v", first, second)
	}
	var n int
	if err := e.db.Read.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("users %d %v", n, err)
	}
}

func TestGoogleLogin_EmailOfAnotherUserIsConflict409(t *testing.T) {
	e := googleEnv(t, map[string]GoogleClaims{"tok": claims("sub-9", "taken@example.com", "X", e0())})
	e.user(t, "u1", "taken@example.com", "Existing")
	rec := e.google("tok", "")
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), `"account_conflict"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var n int
	_ = e.db.Read.QueryRow(`SELECT COUNT(*) FROM user_identities`).Scan(&n)
	if n != 0 {
		t.Fatal("must not link automatically")
	}
}

func TestGoogleLogin_InvalidTokenAndBadBodyAndNotConfigured(t *testing.T) {
	e := googleEnv(t, nil)
	if rec := e.google("garbage", ""); rec.Code != 401 || !strings.Contains(rec.Body.String(), `"invalid_google_token"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := e.doH("POST", "/v1/auth/google", "", `{}`); rec.Code != 400 || !strings.Contains(rec.Body.String(), `"fields":["idToken"]`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := e.doH("POST", "/v1/auth/google", "", `nope`); rec.Code != 400 {
		t.Fatalf("%d", rec.Code)
	}
	off := newEnv(t) // no verifier
	if rec := off.google("tok", ""); rec.Code != 503 {
		t.Fatalf("not configured: %d", rec.Code)
	}
	if rec := off.doH("DELETE", "/v1/me", "x", `{"reauth":{"googleIdToken":"t"}}`); rec.Code != 401 {
		t.Fatalf("%d", rec.Code)
	}
}

func TestGoogleLogin_DisplayNameFallbackAndTruncation(t *testing.T) {
	e := googleEnv(t, map[string]GoogleClaims{
		"noname": claims("s1", "misty@example.com", "", e0()),
		"long":   claims("s2", "brock@example.com", strings.Repeat("n", 80), e0()),
	})
	if u := decodeLogin(t, e.google("noname", "")).User; u.DisplayName != "misty" {
		t.Fatalf("%q", u.DisplayName)
	}
	if u := decodeLogin(t, e.google("long", "")).User; len(u.DisplayName) != 50 {
		t.Fatalf("%d", len(u.DisplayName))
	}
}

func TestDeleteMe_ReauthRules(t *testing.T) {
	e := googleEnv(t, nil)
	now := e.clk.Now()
	e.svc.EnableGoogle(fakeVerifier{map[string]GoogleClaims{
		"login":   claims("sub-1", "ash@example.com", "Ash", now),
		"login2":  claims("sub-2", "gary@example.com", "Gary", now),
		"fresh":   claims("sub-1", "ash@example.com", "Ash", now.Add(-4*time.Minute)),
		"old":     claims("sub-1", "ash@example.com", "Ash", now.Add(-6*time.Minute)),
		"future":  claims("sub-1", "ash@example.com", "Ash", now.Add(10*time.Minute)),
		"someone": claims("sub-2", "gary@example.com", "Gary", now),
	}}, e.db)
	ash := decodeLogin(t, e.google("login", ""))
	gary := decodeLogin(t, e.google("login2", ""))
	del := func(token, body string) *httpRecorder { return e.doH("DELETE", "/v1/me", token, body) }

	for name, body := range map[string]string{
		"other google account": `{"reauth":{"googleIdToken":"someone"}}`,
		"older than 5 minutes": `{"reauth":{"googleIdToken":"old"}}`,
		"issued in the future": `{"reauth":{"googleIdToken":"future"}}`,
		"invalid token":        `{"reauth":{"googleIdToken":"zzz"}}`,
		"empty token":          `{"reauth":{"googleIdToken":""}}`,
		"password form (P2)":   `{"reauth":{"password":"x"}}`,
	} {
		rec := del(ash.Session.AccessToken, body)
		if rec.Code != 403 || !strings.Contains(rec.Body.String(), `"reauth_failed"`) {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if rec := del(ash.Session.AccessToken, `{}`); rec.Code != 400 {
		t.Errorf("missing reauth: %d", rec.Code)
	}
	if rec := del("", `{"reauth":{"googleIdToken":"fresh"}}`); rec.Code != 401 {
		t.Errorf("no bearer: %d", rec.Code)
	}
	if rec := e.do("GET", "/v1/me", ash.Session.AccessToken, ""); rec.Code != 200 {
		t.Fatal("failed reauth must not delete anything")
	}

	if rec := del(ash.Session.AccessToken, `{"reauth":{"googleIdToken":"fresh"}}`); rec.Code != 204 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	// Cascade: sessions and identities are gone, the other user is untouched.
	if rec := e.do("GET", "/v1/me", ash.Session.AccessToken, ""); rec.Code != 401 {
		t.Fatal("session survived account deletion")
	}
	if rec := e.refresh(ash.Session.RefreshToken); rec.Code != 401 {
		t.Fatal("refresh token survived account deletion")
	}
	var n int
	_ = e.db.Read.QueryRow(`SELECT COUNT(*) FROM user_identities WHERE subject='sub-1'`).Scan(&n)
	if n != 0 {
		t.Fatal("identity survived")
	}
	if rec := e.do("GET", "/v1/me", gary.Session.AccessToken, ""); rec.Code != 200 {
		t.Fatal("other user affected")
	}
	// The same Google account can sign up again as a brand new user.
	if again := decodeLogin(t, e.google("login", "")); again.User.ID == ash.User.ID {
		t.Fatal("deleted user came back")
	}
}

func TestLogsNeverContainGoogleIDTokens(t *testing.T) {
	e := googleEnv(t, map[string]GoogleClaims{"SECRET-ID-TOKEN-1": claims("s", "a@x.io", "A", e0())})
	e.google("SECRET-ID-TOKEN-1", "")
	e.google("SECRET-BAD-TOKEN-2", "")
	e.doH("DELETE", "/v1/me", "nope", `{"reauth":{"googleIdToken":"SECRET-ID-TOKEN-3"}}`)
	res := decodeLogin(t, e.google("SECRET-ID-TOKEN-1", ""))
	e.doH("DELETE", "/v1/me", res.Session.AccessToken, `{"reauth":{"googleIdToken":"SECRET-BAD-TOKEN-4"}}`)
	logs := e.log.String()
	for _, secret := range []string{"SECRET-ID-TOKEN", "SECRET-BAD-TOKEN", res.Session.AccessToken, res.Session.RefreshToken} {
		if strings.Contains(logs, secret) {
			t.Fatalf("logs contain %q:\n%s", secret, logs)
		}
	}
	if !strings.Contains(logs, "google login rejected") || !strings.Contains(logs, "reauth rejected") {
		t.Fatalf("rejections must be logged:\n%s", logs)
	}
}

func TestConcurrentFirstLoginsCreateOneUser(t *testing.T) {
	e := googleEnv(t, map[string]GoogleClaims{"tok": claims("sub-1", "ash@example.com", "Ash", e0())})
	const n = 8
	ids := make(chan string, n)
	for range n {
		go func() {
			res, err := e.svc.LoginWithGoogle(t.Context(), "tok", "")
			if err != nil {
				ids <- "ERR " + err.Error()
				return
			}
			ids <- res.User.ID
		}()
	}
	first := <-ids
	for range n - 1 {
		if got := <-ids; got != first || strings.HasPrefix(got, "ERR") {
			t.Fatalf("%q vs %q", got, first)
		}
	}
}

// --- IDTokenVerifier (the real claim checks, with idtoken.Validate stubbed) ---

func payload(iss, aud string, claims map[string]any) *idtoken.Payload {
	return &idtoken.Payload{Issuer: iss, Audience: aud, Subject: "sub-1", IssuedAt: 1_700_000_000, Claims: claims}
}

func TestIDTokenVerifier_ClaimChecks(t *testing.T) {
	good := map[string]any{"email": "ash@example.com", "email_verified": true, "name": "Ash"}
	cases := []struct {
		name string
		p    *idtoken.Payload
		err  error
		ok   bool
	}{
		{"valid", payload("https://accounts.google.com", "web-1", good), nil, true},
		{"valid, bare issuer", payload("accounts.google.com", "web-2", good), nil, true},
		{"email_verified as string", payload("accounts.google.com", "web-1", map[string]any{"email": "a@b.c", "email_verified": "true"}), nil, true},
		{"signature / expiry failure", nil, errors.New("idtoken: token expired"), false},
		{"audience not in list", payload("accounts.google.com", "other-app", good), nil, false},
		{"wrong issuer", payload("https://evil.example.com", "web-1", good), nil, false},
		{"email not verified", payload("accounts.google.com", "web-1", map[string]any{"email": "a@b.c", "email_verified": false}), nil, false},
		{"email_verified missing", payload("accounts.google.com", "web-1", map[string]any{"email": "a@b.c"}), nil, false},
		{"email_verified string false", payload("accounts.google.com", "web-1", map[string]any{"email": "a@b.c", "email_verified": "false"}), nil, false},
		{"no email", payload("accounts.google.com", "web-1", map[string]any{"email_verified": true}), nil, false},
		{"no subject", &idtoken.Payload{Issuer: "accounts.google.com", Audience: "web-1", Claims: good}, nil, false},
	}
	for _, c := range cases {
		v := &IDTokenVerifier{ClientIDs: []string{"web-1", "web-2"}, validate: func(_ context.Context, _, aud string) (*idtoken.Payload, error) {
			if aud != "" {
				t.Errorf("%s: audience must be validated by us, not passed to Validate (got %q)", c.name, aud)
			}
			return c.p, c.err
		}}
		got, err := v.Verify(t.Context(), "tok")
		if c.ok {
			if err != nil || got.Subject != "sub-1" || got.Email == "" || !got.EmailVerified || got.IssuedAt.Unix() != 1_700_000_000 {
				t.Errorf("%s: %+v %v", c.name, got, err)
			}
		} else if !errors.Is(err, ErrInvalidGoogleToken) {
			t.Errorf("%s: err %v", c.name, err)
		}
	}
}
