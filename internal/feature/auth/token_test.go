package auth

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// forge signs a token with the given method, key and kid; edit changes the
// otherwise valid claims.
func forge(t *testing.T, e *env, method jwt.SigningMethod, key any, kid string, edit func(jwt.MapClaims)) string {
	t.Helper()
	c := jwt.MapClaims{
		"iss": testIss, "aud": Audience, "sub": "u1", "sid": "s1",
		"iat": e.clk.Now().Unix(), "exp": e.clk.Now().Add(DefaultAccessTokenTTL).Unix(),
	}
	if edit != nil {
		edit(c)
	}
	tok := jwt.NewWithClaims(method, c)
	if kid != "" {
		tok.Header["kid"] = kid
	}
	s, err := tok.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAccessToken_HasTheDocumentedHeaderAndClaims(t *testing.T) {
	e := newEnv(t)
	e.user(t, "u1", "a@x.io", "A")
	pair := e.login(t, "u1", "")
	c := jwt.MapClaims{}
	tok, _, err := jwt.NewParser().ParseUnverified(pair.AccessToken, c)
	if err != nil {
		t.Fatal(err)
	}
	if tok.Header["alg"] != "HS256" || tok.Header["kid"] != "k1" {
		t.Fatalf("header %v", tok.Header)
	}
	p, err := e.svc.Authenticate(t.Context(), pair.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	iat, exp := e.clk.Now().Unix(), e.clk.Now().Add(DefaultAccessTokenTTL).Unix()
	if c["iss"] != testIss || c["sub"] != "u1" || c["sid"] != p.SessionID || p.UserID != "u1" || c["iat"] != float64(iat) || c["exp"] != float64(exp) {
		t.Fatalf("claims %v", c)
	}
	if aud, err := c.GetAudience(); err != nil || len(aud) != 1 || aud[0] != "pokepoke-api" {
		t.Fatalf("aud %v %v", aud, err)
	}
}

func TestAccessToken_Rejections(t *testing.T) {
	e := newEnv(t)
	e.user(t, "u1", "a@x.io", "A")
	pair := e.login(t, "u1", "")
	hs := jwt.SigningMethodHS256
	past := func(c jwt.MapClaims) { c["exp"] = e.clk.Now().Add(-time.Hour).Unix() }
	set := func(k string, v any) func(jwt.MapClaims) { return func(c jwt.MapClaims) { c[k] = v } }
	del := func(k string) func(jwt.MapClaims) { return func(c jwt.MapClaims) { delete(c, k) } }
	parts := strings.Split(pair.AccessToken, ".")
	otherKey := []byte("another-signing-key-0123456789abcdef")

	cases := map[string]string{
		"wrong signature":            forge(t, e, hs, otherKey, "k1", nil),
		"alg none":                   forge(t, e, jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, "k1", nil),
		"alg HS384":                  forge(t, e, jwt.SigningMethodHS384, testSecret, "k1", nil),
		"alg HS512":                  forge(t, e, jwt.SigningMethodHS512, testSecret, "k1", nil),
		"wrong issuer":               forge(t, e, hs, testSecret, "k1", set("iss", "https://other.test")),
		"missing issuer":             forge(t, e, hs, testSecret, "k1", del("iss")),
		"wrong audience":             forge(t, e, hs, testSecret, "k1", set("aud", "someone-else")),
		"missing audience":           forge(t, e, hs, testSecret, "k1", del("aud")),
		"unknown kid":                forge(t, e, hs, testSecret, "k9", nil),
		"no kid":                     forge(t, e, hs, testSecret, "", nil),
		"no exp":                     forge(t, e, hs, testSecret, "k1", del("exp")),
		"no sub":                     forge(t, e, hs, testSecret, "k1", del("sub")),
		"no sid":                     forge(t, e, hs, testSecret, "k1", del("sid")),
		"not a JWT":                  "hello",
		"three junk parts":           "a.b.c",
		"tampered payload":           parts[0] + "." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"u2"}`)) + "." + parts[2],
		"refresh token as bearer":    pair.RefreshToken,
		"too long":                   strings.Repeat("a", maxAccessTokenLen+1),
		"expired and wrong issuer":   forge(t, e, hs, testSecret, "k1", func(c jwt.MapClaims) { past(c); c["iss"] = "x" }),
		"expired and wrong audience": forge(t, e, hs, testSecret, "k1", func(c jwt.MapClaims) { past(c); c["aud"] = "x" }),
		"expired and bad signature":  forge(t, e, hs, otherKey, "k1", past),
	}
	for name, tok := range cases {
		t.Run(name, func(t *testing.T) {
			rec := e.do("GET", "/v1/me", tok, "")
			if rec.Code != 401 || rec.Header().Get("WWW-Authenticate") != "Bearer" || !strings.Contains(rec.Body.String(), `"unauthorized"`) {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
		})
	}
	if rec := e.do("GET", "/v1/me", forge(t, e, hs, testSecret, "k1", nil), ""); rec.Code != 200 {
		t.Fatalf("the unedited forged token must be valid: %d %s", rec.Code, rec.Body)
	}
}

func TestAccessToken_ExpiryHas30SecondsLeeway(t *testing.T) {
	e := newEnv(t)
	e.user(t, "u1", "a@x.io", "A")
	tok := e.session(t, "u1", "")
	e.clk.Advance(DefaultAccessTokenTTL + 29*time.Second)
	if rec := e.do("GET", "/v1/me", tok, ""); rec.Code != 200 {
		t.Fatalf("within leeway: %d %s", rec.Code, rec.Body)
	}
	e.clk.Advance(2 * time.Second)
	if rec := e.do("GET", "/v1/me", tok, ""); rec.Code != 401 || !strings.Contains(rec.Body.String(), `"token_expired"`) {
		t.Fatalf("past leeway: %d %s", rec.Code, rec.Body)
	}
}

func TestAccessToken_KeyRotation(t *testing.T) {
	clk := &fakeClock{t: e0()}
	oldKey := SigningKey{ID: "old", Secret: testSecret}
	newKey := SigningKey{ID: "new", Secret: []byte("another-signing-key-0123456789abcdef")}
	issuer := func(keys ...SigningKey) *JWTIssuer {
		i, err := NewJWTIssuer(keys, testIss, time.Minute, clk)
		if err != nil {
			t.Fatal(err)
		}
		return i
	}
	tok, _, err := issuer(oldKey).Issue("u1", "s1")
	if err != nil {
		t.Fatal(err)
	}
	both := issuer(newKey, oldKey)
	if p, err := both.Verify(tok); err != nil || p != (Principal{UserID: "u1", SessionID: "s1"}) {
		t.Fatalf("old key still listed: %+v %v", p, err)
	}
	newTok, _, err := both.Issue("u1", "s1")
	if err != nil {
		t.Fatal(err)
	}
	only := issuer(newKey)
	if _, err := only.Verify(newTok); err != nil {
		t.Fatalf("the first key signs: %v", err)
	}
	if _, err := only.Verify(tok); err == nil {
		t.Fatal("a removed key must not verify")
	}
}

func TestNewJWTIssuer_RejectsIncompleteSettings(t *testing.T) {
	clk := &fakeClock{t: e0()}
	keys := []SigningKey{{ID: "k", Secret: testSecret}}
	for name, f := range map[string]func() (*JWTIssuer, error){
		"no key":    func() (*JWTIssuer, error) { return NewJWTIssuer(nil, testIss, time.Minute, clk) },
		"no issuer": func() (*JWTIssuer, error) { return NewJWTIssuer(keys, "", time.Minute, clk) },
		"no ttl":    func() (*JWTIssuer, error) { return NewJWTIssuer(keys, testIss, 0, clk) },
	} {
		if _, err := f(); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}
