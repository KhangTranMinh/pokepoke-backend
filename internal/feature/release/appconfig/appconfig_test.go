package appconfig

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseVersion_TableOfValidAndInvalid(t *testing.T) {
	cases := []struct {
		in   string
		want string // "" = invalid
	}{
		{"1.6.0", "1.6.0"},
		{"0.0.0", "0.0.0"},
		{"10.20.30", "10.20.30"},
		{"1.6.0-beta.1", "1.6.0"},
		{"1.6.0+501", "1.6.0"},
		{"1.6.0-dev+abc", "1.6.0"},
		{"", ""},
		{"1.6", ""},
		{"1.6.0.1", ""},
		{"v1.6.0", ""},
		{"1.6.x", ""},
		{"1.6.0-", ""},
		{"1.6.0 beta", ""},
		{" 1.6.0", ""},
		{"-1.0.0", ""},
		{"1234567890.0.0", ""},
		{"1.6.0-" + strings.Repeat("a", maxVersionLen), ""},
	}
	for _, c := range cases {
		v, ok := ParseVersion(c.in)
		got := ""
		if ok {
			got = v.String()
		}
		if got != c.want {
			t.Errorf("ParseVersion(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestVersionCompare_IsNumericPerPart(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.6.0", "1.6.0", 0},
		{"1.6.0-beta", "1.6.0", 0},
		{"1.9.0", "1.10.0", -1},
		{"1.6.1", "1.6.0", 1},
		{"2.0.0", "1.99.99", 1},
		{"0.9.9", "1.0.0", -1},
	}
	for _, c := range cases {
		a, _ := ParseVersion(c.a)
		b, _ := ParseVersion(c.b)
		if got := a.Compare(b); got != c.want {
			t.Errorf("Compare(%s, %s) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

const storeURL = "https://play.google.com/store/apps/details?id=com.khangtm.pokepoke"

var testPolicy = Policy{
	Android: Settings{MinVersion: "1.6.0", LatestVersion: "1.7.0", UpdateURL: storeURL},
	IOS:     Settings{MinVersion: "2.0.0"},
}

// Policy makes a fixed Policy usable as Rules.
func (p Policy) Policy() Policy { return p }

func testHandler(p Rules) (http.Handler, *bytes.Buffer) {
	logs := &bytes.Buffer{}
	h := NewHandler(p, slog.New(slog.NewJSONHandler(logs, nil)))
	mux := http.NewServeMux()
	h.Register(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	return h.Middleware(mux), logs
}

func serve(h http.Handler, path, platform, version string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil)
	if platform != "" {
		r.Header.Set(HeaderPlatform, platform)
	}
	if version != "" {
		r.Header.Set(HeaderVersion, version)
	}
	r.Header.Set("Authorization", "Bearer secret-token")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestAppConfig_ReturnsTheConfiguredRulesPerPlatform(t *testing.T) {
	cases := []struct {
		name, path string
		policy     Policy
		want       string
	}{
		{"android", "/v1/app-config?platform=android", testPolicy,
			`{"platform":"android","minVersion":"1.6.0","latestVersion":"1.7.0","updateUrl":"` + storeURL + `"}`},
		{"ios without latest and url", "/v1/app-config?platform=ios", testPolicy,
			`{"platform":"ios","minVersion":"2.0.0","latestVersion":null,"updateUrl":null}`},
		{"defaults", "/v1/app-config?platform=android", Policy{},
			`{"platform":"android","minVersion":"0.0.0","latestVersion":null,"updateUrl":null}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, _ := testHandler(c.policy)
			w := serve(h, c.path, "", "")
			// The store URL holds no character the JSON encoder escapes.
			if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != c.want {
				t.Fatalf("got %d %s", w.Code, w.Body)
			}
			if got := w.Header().Get("Cache-Control"); got != "public, max-age=300" {
				t.Errorf("Cache-Control = %q", got)
			}
		})
	}
}

func TestAppConfig_MissingOrUnknownPlatformIs400(t *testing.T) {
	h, _ := testHandler(testPolicy)
	for _, path := range []string{"/v1/app-config", "/v1/app-config?platform=", "/v1/app-config?platform=web", "/v1/app-config?platform=Android"} {
		w := serve(h, path, "", "")
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"code":"invalid_parameter"`) {
			t.Errorf("%s: got %d %s", path, w.Code, w.Body)
		}
		if w.Header().Get("Cache-Control") != "" {
			t.Errorf("%s: an error must not be cached", path)
		}
	}
}

func TestMiddleware_BlocksOnlyReadableVersionsBelowTheMinimum(t *testing.T) {
	cases := []struct {
		name, path, platform, version string
		policy                        Policy
		blocked                       bool
	}{
		{"android below", "/v1/pokemon", Android, "1.5.9", testPolicy, true},
		{"android equal", "/v1/pokemon", Android, "1.6.0", testPolicy, false},
		{"android equal with suffix", "/v1/pokemon", Android, "1.6.0-qa", testPolicy, false},
		{"android above", "/v1/pokemon", Android, "1.10.0", testPolicy, false},
		{"ios below", "/v1/me", IOS, "1.9.9", testPolicy, true},
		{"ios equal", "/v1/me", IOS, "2.0.0", testPolicy, false},
		{"ios above", "/v1/me", IOS, "2.0.1", testPolicy, false},
		{"no headers", "/v1/me", "", "", testPolicy, false},
		{"platform only", "/v1/me", Android, "", testPolicy, false},
		{"version only", "/v1/me", "", "1.0.0", testPolicy, false},
		{"unknown platform", "/v1/me", "web", "1.0.0", testPolicy, false},
		{"malformed version", "/v1/me", Android, "1.0", testPolicy, false},
		{"no minimum configured", "/v1/me", Android, "0.0.1", Policy{}, false},
		{"auth is gated", "/v1/auth/refresh", Android, "1.0.0", testPolicy, true},
		{"unknown path is gated", "/nope", Android, "1.0.0", testPolicy, true},
		{"health exempt", "/health/live", Android, "1.0.0", testPolicy, false},
		{"admin exempt", "/admin", Android, "1.0.0", testPolicy, false},
		{"admin page exempt", "/admin/operations/devices", Android, "1.0.0", testPolicy, false},
		{"images exempt", "/images/thumb/1.png", Android, "1.0.0", testPolicy, false},
		{"heartbeat exempt", "/v1/heartbeat", Android, "1.0.0", testPolicy, false},
		{"app config exempt", "/v1/app-config?platform=android", Android, "1.0.0", testPolicy, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, logs := testHandler(c.policy)
			w := serve(h, c.path, c.platform, c.version)
			if got := w.Code == http.StatusUpgradeRequired; got != c.blocked {
				t.Fatalf("blocked = %v, want %v (status %d)", got, c.blocked, w.Code)
			}
			if got := strings.Count(logs.String(), "app update required"); got != map[bool]int{true: 1}[c.blocked] {
				t.Errorf("log lines = %d", got)
			}
			if strings.Contains(logs.String(), "secret-token") {
				t.Error("the log holds the token")
			}
		})
	}
}

func TestMiddleware_426BodyCarriesTheMinimumAndTheUpdateURL(t *testing.T) {
	h, _ := testHandler(testPolicy)
	for _, c := range []struct{ platform, min, url string }{{Android, "1.6.0", storeURL}, {IOS, "2.0.0", ""}} {
		w := serve(h, "/v1/me", c.platform, "0.1.0")
		var body struct {
			Error map[string]any `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		url, hasURL := body.Error["updateUrl"]
		if body.Error["code"] != "update_required" || body.Error["minVersion"] != c.min || hasURL != (c.url != "") || (hasURL && url != c.url) {
			t.Errorf("%s: body = %s", c.platform, w.Body)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: 426 must not be cached", c.platform)
		}
	}
}
