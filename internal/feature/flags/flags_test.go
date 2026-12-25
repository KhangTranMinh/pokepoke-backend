package flags

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/server"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

const (
	userID    = "0190d0f2-0000-7000-8000-000000000001"
	installID = "0190d0f2-1111-7222-8333-944444444444"
)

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

func on(percent int) Settings {
	return Settings{Enabled: true, Android: true, IOS: true, MinAndroid: "0.0.0", MinIOS: "0.0.0", Percent: percent}
}

func android(user, install string) Subject {
	return Subject{UserID: user, InstallationID: install, Platform: "android", Version: "1.7.0"}
}

func TestEvaluate_FollowsTheOrderOfTheContract(t *testing.T) {
	with := func(f func(*Settings)) Settings {
		s := on(100)
		f(&s)
		return s
	}
	ios := Subject{UserID: userID, Platform: "ios", Version: "2.0.0"}
	for name, tc := range map[string]struct {
		set     Settings
		listed  bool
		subject Subject
		want    bool
	}{
		"all open":                      {on(100), false, android(userID, ""), true},
		"1: off beats the list":         {with(func(s *Settings) { s.Enabled = false }), true, android(userID, ""), false},
		"2: android off beats the list": {with(func(s *Settings) { s.Android = false }), true, android(userID, ""), false},
		"2: android off, ios on":        {with(func(s *Settings) { s.Android = false }), false, ios, true},
		"2: ios off":                    {with(func(s *Settings) { s.IOS = false }), true, ios, false},
		"2: below android minimum":      {with(func(s *Settings) { s.MinAndroid = "1.7.1" }), true, android(userID, ""), false},
		"2: at android minimum":         {with(func(s *Settings) { s.MinAndroid = "1.7.0" }), false, android(userID, ""), true},
		"2: below ios minimum":          {with(func(s *Settings) { s.MinIOS = "2.1.0" }), true, ios, false},
		"2: suffix is ignored":          {with(func(s *Settings) { s.MinAndroid = "1.7.0" }), false, Subject{Platform: "android", Version: "1.7.0-dev"}, true},
		"2: no platform header":         {on(100), true, Subject{UserID: userID, Version: "1.7.0"}, false},
		"2: unknown platform":           {on(100), true, Subject{UserID: userID, Platform: "web", Version: "1.7.0"}, false},
		"2: no version header":          {on(100), true, Subject{UserID: userID, Platform: "android"}, false},
		"2: unreadable version":         {on(100), true, Subject{UserID: userID, Platform: "android", Version: "1.7"}, false},
		"3: listed beats 0%":            {on(0), true, android(userID, ""), true},
		"4: 0% user":                    {on(0), false, android(userID, installID), false},
		"4: 0% anonymous without id":    {on(0), false, android("", ""), false},
		"4: 100% anonymous without id":  {on(100), false, android("", ""), true},
		"4: 99% anonymous without id":   {on(99), false, android("", ""), false},
		// bucket("quiz", userID) = 78, bucket("quiz", installID) = 21.
		"4: the user id wins over the installation": {on(50), false, android(userID, installID), false},
		"4: installation when signed out":           {on(50), false, android("", installID), true},
	} {
		if got := evaluate(Quiz, tc.set, tc.listed, tc.subject); got != tc.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}

func TestBucket_FixedSHA256Vectors(t *testing.T) {
	// First 4 bytes of SHA-256("<key>:<id>"), big endian, mod 100; computed with shasum.
	for _, tc := range []struct {
		key, id string
		want    int
	}{
		{Quiz, userID, 78},    // 8e5b7422
		{Chatbot, userID, 83}, // 83cdaa57
		{Quiz, installID, 21}, // f3b9b8a9
	} {
		if got := bucket(tc.key, tc.id); got != tc.want {
			t.Errorf("bucket(%s, %s) = %d, want %d", tc.key, tc.id, got, tc.want)
		}
	}
	if evaluate(Quiz, on(78), false, android(userID, "")) || !evaluate(Quiz, on(79), false, android(userID, "")) {
		t.Error("a bucket is in when it is below the percentage")
	}
}

func TestRollout_RaisingThePercentageNeverRemovesAnyoneAndAnswersAreStable(t *testing.T) {
	prev := map[int]bool{}
	for percent := 0; percent <= 100; percent++ {
		n := 0
		for i := range 500 {
			s := android(fmt.Sprintf("user-%d", i), "")
			got := evaluate(Quiz, on(percent), false, s)
			if got != evaluate(Quiz, on(percent), false, s) {
				t.Fatalf("user %d: unstable answer", i)
			}
			if prev[i] && !got {
				t.Fatalf("user %d lost the feature at %d%%", i, percent)
			}
			prev[i] = got
			if got {
				n++
			}
		}
		if (percent == 0 && n != 0) || (percent == 100 && n != 500) || (percent == 50 && (n < 200 || n > 300)) {
			t.Fatalf("%d%%: %d of 500", percent, n)
		}
	}
}

type env struct {
	db     *db.DB
	clk    *fakeClock
	auth   *auth.Service
	svc    *Service
	h      http.Handler
	token  string
	userID string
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
	tokens, err := auth.NewJWTIssuer([]auth.SigningKey{{ID: "k1", Secret: []byte("test-signing-key-0123456789abcdef")}}, "https://pokepoke.test", 15*time.Minute, clk)
	if err != nil {
		t.Fatal(err)
	}
	a := auth.NewService(d, tokens, clk, quiet)
	if err := d.CreateUser(t.Context(), db.NewUser{ID: userID, Email: "ash@example.com", EmailVerified: true, DisplayName: "Ash", CreatedAt: clk.Now().UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	sess, err := a.NewSession(t.Context(), userID, "")
	if err != nil {
		t.Fatal(err)
	}
	svc, err := NewService(t.Context(), d, clk, quiet)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{db: d, clk: clk, auth: a, svc: svc, token: sess.AccessToken, userID: userID}
	quizRoute := func(mux *http.ServeMux) {
		mux.HandleFunc("GET /v1/quizzes/random", auth.Require(a, quiet, Require(svc, Quiz, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		})))
	}
	e.h = server.NewHandler(quiet, d, NewHandler(svc, a, quiet).Register, quizRoute)
	return e
}

func (e *env) get(path string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func appHeaders(extra ...string) map[string]string {
	h := map[string]string{appconfig.HeaderPlatform: "android", appconfig.HeaderVersion: "1.7.0", httpx.HeaderInstallationID: installID}
	for i := 0; i+1 < len(extra); i += 2 {
		h[extra[i]] = extra[i+1]
	}
	return h
}

func (e *env) features(t *testing.T, headers map[string]string) map[string]bool {
	t.Helper()
	rec := e.get("/v1/features", headers)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	var body struct {
		Features map[string]bool `json:"features"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Features
}

func (e *env) save(t *testing.T, key string, s Settings) {
	t.Helper()
	if _, err := e.svc.Save(t.Context(), key, s, "admin", "req-1"); err != nil {
		t.Fatal(err)
	}
}

// sampleFeatures is the example of api.md §13.1.
const sampleFeatures = `{
  "features": {
    "credit_balance": true,
    "event_tracking": true,
    "cross_platform_demo": false,
    "quiz": false,
    "chatbot": false,
    "rewards": false,
    "collection": false,
    "topup": false,
    "subscription": false,
    "appearance": false,
    "inapp": false
  }
}`

func TestGetFeatures_MatchesTheContractSample(t *testing.T) {
	e := newEnv(t)
	e.save(t, CreditBalance, on(100))
	e.save(t, EventTracking, on(100))
	rec := e.get("/v1/features", appHeaders())
	var got, want any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(sampleFeatures), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %s", rec.Body)
	}
}

func TestGetFeatures_EverythingIsOffWithoutStoredFlagsOrHeaders(t *testing.T) {
	e := newEnv(t)
	for name, headers := range map[string]map[string]string{"app headers": appHeaders(), "nothing saved": nil} {
		got := e.features(t, headers)
		if len(got) != len(Definitions()) {
			t.Fatalf("%s: %d keys", name, len(got))
		}
		for key, v := range got {
			if v {
				t.Errorf("%s: %s is on", name, key)
			}
		}
	}
	e.save(t, Quiz, on(100))
	if e.features(t, nil)["quiz"] {
		t.Error("on without platform and version headers")
	}
	// No installation id, or a malformed one: only a full rollout.
	noID := map[string]string{appconfig.HeaderPlatform: "android", appconfig.HeaderVersion: "1.7.0"}
	if !e.features(t, noID)["quiz"] {
		t.Error("100%% without an id must be on")
	}
	e.save(t, Quiz, on(99))
	if e.features(t, noID)["quiz"] || e.features(t, appHeaders(httpx.HeaderInstallationID, "junk"))["quiz"] {
		t.Error("below 100%% without a usable id must be off")
	}
}

func TestGetFeatures_UsesTheUserWhenSignedInAndChangesApplyAtOnce(t *testing.T) {
	e := newEnv(t)
	signedIn := appHeaders("Authorization", "Bearer "+e.token)
	// bucket(quiz, user) = 78, bucket(quiz, installation) = 21.
	e.save(t, Quiz, on(50))
	if !e.features(t, appHeaders())["quiz"] || e.features(t, signedIn)["quiz"] {
		t.Fatal("anonymous callers go by installation id, signed in ones by user id")
	}
	if _, err := e.svc.SetUser(t.Context(), Quiz, e.userID, true, "admin", "r"); err != nil {
		t.Fatal(err)
	}
	if !e.features(t, signedIn)["quiz"] {
		t.Fatal("listed user does not have the feature")
	}
	if _, err := e.svc.SetUser(t.Context(), Quiz, e.userID, false, "admin", "r"); err != nil {
		t.Fatal(err)
	}
	if e.features(t, signedIn)["quiz"] {
		t.Fatal("removed user still has the feature")
	}
	off := on(100)
	off.Enabled = false
	e.save(t, Quiz, off)
	if e.features(t, appHeaders())["quiz"] {
		t.Fatal("switching off did not apply at once")
	}
}

func TestGetFeatures_BadOrExpiredBearerIs401(t *testing.T) {
	e := newEnv(t)
	check := func(header, code string) {
		t.Helper()
		rec := e.get("/v1/features", appHeaders("Authorization", header))
		var body httpx.ErrorBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusUnauthorized || body.Error.Code != code {
			t.Errorf("%q: %d %s", header, rec.Code, rec.Body)
		}
	}
	check("Bearer nonsense", httpx.CodeUnauthorized)
	check("Basic abc", httpx.CodeUnauthorized)
	e.clk.Advance(time.Hour)
	check("Bearer "+e.token, httpx.CodeTokenExpired)
}

func TestRequire_Answers403FeatureDisabled(t *testing.T) {
	e := newEnv(t)
	headers := appHeaders("Authorization", "Bearer "+e.token)
	rec := e.get("/v1/quizzes/random", headers)
	var body httpx.ErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusForbidden || body.Error.Code != "feature_disabled" || body.Error.Feature != "quiz" || body.Error.RequestID == "" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	e.save(t, Quiz, on(0))
	if _, err := e.svc.SetUser(t.Context(), Quiz, e.userID, true, "admin", "r"); err != nil {
		t.Fatal(err)
	}
	if rec := e.get("/v1/quizzes/random", headers); rec.Code != http.StatusNoContent {
		t.Fatalf("listed user: %d %s", rec.Code, rec.Body)
	}
}

func TestService_ReloadsFromTheDatabaseAndIgnoresUnknownKeys(t *testing.T) {
	e := newEnv(t)
	e.save(t, Quiz, on(0))
	if _, err := e.svc.SetUser(t.Context(), Quiz, e.userID, true, "admin", "r"); err != nil {
		t.Fatal(err)
	}
	// A row left behind by a key that is no longer in the code.
	if _, _, err := e.db.SaveFeatureFlag(t.Context(), db.FlagChange{Key: "retired", ChangedBy: "admin"}, on(100)); err != nil {
		t.Fatal(err)
	}
	svc, err := NewService(t.Context(), e.db, e.clk, quiet)
	if err != nil {
		t.Fatal(err)
	}
	if !svc.Enabled(t.Context(), Quiz, android(e.userID, "")) {
		t.Error("stored flag and user were not loaded")
	}
	if svc.Enabled(t.Context(), "retired", android(e.userID, "")) {
		t.Error("unknown key is on")
	}
	if _, ok := svc.All(t.Context(), android(e.userID, ""))["retired"]; ok {
		t.Error("unknown key is listed")
	}
	if _, err := svc.Save(t.Context(), "retired", on(1), "admin", "r"); !errors.Is(err, ErrUnknownKey) {
		t.Errorf("save unknown key: %v", err)
	}
	if _, err := svc.SetUser(t.Context(), "retired", e.userID, true, "admin", "r"); !errors.Is(err, ErrUnknownKey) {
		t.Errorf("list user on unknown key: %v", err)
	}
}

func TestService_HistoryRecordsOnlyRealChangesAndSurvivesAccountDeletion(t *testing.T) {
	e := newEnv(t)
	save := func(s Settings) bool {
		changed, err := e.svc.Save(t.Context(), Quiz, s, "admin", "req-9")
		if err != nil {
			t.Fatal(err)
		}
		return changed
	}
	if !save(on(10)) || save(on(10)) {
		t.Fatal("only the first save changes something")
	}
	for range 2 { // adding twice records once
		if _, err := e.svc.SetUser(t.Context(), Quiz, e.userID, true, "admin", "r"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.db.DeleteUser(t.Context(), e.userID); err != nil {
		t.Fatal(err)
	}
	users, err := e.svc.Users(t.Context(), Quiz)
	if err != nil || len(users) != 0 {
		t.Fatalf("users after deletion: %v %v", users, err)
	}
	h, err := e.svc.History(t.Context(), Quiz, 10)
	if err != nil || len(h) != 2 {
		t.Fatalf("history: %+v %v", h, err)
	}
	if h[0].Action != db.FlagUserAdded || h[0].UserEmail != "" {
		t.Errorf("user entry: %+v", h[0])
	}
	if h[1].Old != db.DefaultFlagValues.String() || h[1].New != on(10).String() || h[1].ChangedBy != "admin" || h[1].RequestID != "req-9" {
		t.Errorf("settings entry: %+v", h[1])
	}
	if all, err := e.svc.History(t.Context(), "", 10); err != nil || len(all) != 2 {
		t.Errorf("history of every flag: %d %v", len(all), err)
	}
}

func TestParse_RejectsBadValues(t *testing.T) {
	s, err := Parse(true, true, false, "", "", "25")
	if err != nil || s.MinAndroid != "0.0.0" || s.MinIOS != "0.0.0" || s.Percent != 25 {
		t.Fatalf("%+v %v", s, err)
	}
	for _, bad := range []struct{ android, ios, percent, field string }{
		{"1.0", "", "0", FieldMinAndroid},
		{"", "1.0.0-beta", "0", FieldMinIOS},
		{"", "", "101", FieldPercent},
		{"", "", "-1", FieldPercent},
		{"", "", "half", FieldPercent},
		{"", "", "", FieldPercent},
	} {
		_, err := Parse(true, true, true, bad.android, bad.ios, bad.percent)
		var v ValidationError
		if !errors.As(err, &v) || v[bad.field] == "" || v.Error() == "" {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}
