package events_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/server"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

const (
	install      = "11111111-1111-4111-8111-111111111111"
	otherInstall = "22222222-2222-4222-8222-222222222222"
	session      = "c1a5f0c2-6a52-4c39-9a7a-4f1d2b8e7f33"
	otherSession = "d2b6f1d3-7b63-4d40-8b8b-5a2e3c9f8a44"
)

var start = time.Date(2026, 12, 28, 8, 0, 1, 0, time.UTC)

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

// fakeGoogle accepts an ID token "tok-<name>" as the Google account <name>.
type fakeGoogle struct{ clk *fakeClock }

func (f fakeGoogle) Verify(_ context.Context, tok string) (auth.GoogleClaims, error) {
	name, ok := strings.CutPrefix(tok, "tok-")
	if !ok {
		return auth.GoogleClaims{}, auth.ErrInvalidGoogleToken
	}
	return auth.GoogleClaims{Subject: "sub-" + name, Email: name + "@example.com", EmailVerified: true, Name: name, IssuedAt: f.clk.Now()}, nil
}

type env struct {
	t     *testing.T
	db    *db.DB
	clk   *fakeClock
	auth  *auth.Service
	svc   *events.Service
	flags *flags.Service
	h     http.Handler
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
	clk := &fakeClock{t: start}
	tokens, err := auth.NewJWTIssuer([]auth.SigningKey{{ID: "k1", Secret: []byte("test-signing-key-0123456789abcdef")}}, "https://pokepoke.test", 15*time.Minute, clk)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, db: d, clk: clk, auth: auth.NewService(d, tokens, clk, quiet), svc: events.NewService(d, clk)}
	e.auth.EnableGoogle(fakeGoogle{clk}, d)
	e.auth.EnableActivityLog(e.svc)
	if e.flags, err = flags.NewService(t.Context(), d, clk, quiet); err != nil {
		t.Fatal(err)
	}
	e.setTracking(true)
	e.h = server.NewHandler(quiet, d, events.NewHandler(e.svc, e.auth, e.flags, quiet).Register, auth.NewHandler(e.auth, quiet).Register)
	return e
}

func (e *env) setTracking(on bool) {
	e.t.Helper()
	v := db.DefaultFlagValues
	v.Enabled, v.Percent = on, 100
	if _, err := e.flags.Save(e.t.Context(), flags.EventTracking, v, "admin", "r"); err != nil {
		e.t.Fatal(err)
	}
}

// user creates an account directly (no events) and returns its id and token.
func (e *env) user(n int) (string, string) {
	e.t.Helper()
	id := fmt.Sprintf("0190d0f2-0000-7000-8000-%012d", n)
	if err := e.db.CreateUser(e.t.Context(), db.NewUser{ID: id, Email: fmt.Sprintf("u%d@example.com", n), DisplayName: "U", CreatedAt: 1}); err != nil {
		e.t.Fatal(err)
	}
	a := auth.NewService(e.db, e.issuer(), e.clk, quiet) // records nothing
	s, err := a.NewSession(e.t.Context(), id, "")
	if err != nil {
		e.t.Fatal(err)
	}
	return id, s.AccessToken
}

func (e *env) issuer() auth.TokenIssuer {
	i, err := auth.NewJWTIssuer([]auth.SigningKey{{ID: "k1", Secret: []byte("test-signing-key-0123456789abcdef")}}, "https://pokepoke.test", 15*time.Minute, e.clk)
	if err != nil {
		e.t.Fatal(err)
	}
	return i
}

type event struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	SessionID  string         `json:"sessionId"`
	Seq        int            `json:"seq"`
	OccurredAt string         `json:"occurredAt"`
	Properties map[string]any `json:"properties,omitempty"`
}

func eventID(n int) string { return fmt.Sprintf("7d0b6c1e-2f7e-4a0b-8a53-%012d", n) }

func (e *env) event(n int, name string, props map[string]any) event {
	return event{ID: eventID(n), Name: name, SessionID: session, Seq: n, OccurredAt: e.clk.Now().Format(time.RFC3339Nano), Properties: props}
}

func (e *env) opened(n int, sessionID string) event {
	v := e.event(n, events.AppOpened, nil)
	v.SessionID = sessionID
	return v
}

func headers(extra ...string) map[string]string {
	h := map[string]string{appconfig.HeaderPlatform: "android", appconfig.HeaderVersion: "1.7.0", httpx.HeaderInstallationID: install}
	for i := 0; i+1 < len(extra); i += 2 {
		h[extra[i]] = extra[i+1]
	}
	return h
}

func (e *env) do(path, body string, h map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	for k, v := range h {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func (e *env) post(h map[string]string, batch ...event) *httptest.ResponseRecorder {
	e.t.Helper()
	b, err := json.Marshal(map[string]any{"events": batch})
	if err != nil {
		e.t.Fatal(err)
	}
	return e.do("/v1/events", string(b), h)
}

// send posts and requires 200.
func (e *env) send(h map[string]string, batch ...event) events.Result {
	e.t.Helper()
	rec := e.post(h, batch...)
	var res events.Result
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &res) != nil {
		e.t.Fatalf("post: %d %s", rec.Code, rec.Body)
	}
	return res
}

func bearer(token string) []string { return []string{"Authorization", "Bearer " + token} }

func (e *env) query(q string, args ...any) []string {
	e.t.Helper()
	rows, err := e.db.Read.QueryContext(e.t.Context(), q, args...)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s sql.NullString
		if err := rows.Scan(&s); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, s.String)
	}
	if err := rows.Err(); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *env) count() int { return len(e.query("SELECT id FROM events")) }

// userOf is the user of event n, "" when it has none.
func (e *env) userOf(n int) string {
	e.t.Helper()
	u := e.query("SELECT user_id FROM events WHERE id = ?", eventID(n))
	if len(u) != 1 {
		e.t.Fatalf("event %d: %d rows", n, len(u))
	}
	return u[0]
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var body httpx.ErrorBody
	if rec.Code != status || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Error.Code != code {
		t.Errorf("got %d %s, want %d %s", rec.Code, rec.Body, status, code)
	}
}

// The request and responses of api.md §15.1, field for field.
func TestPost_MatchesTheSamplesOfTheContract(t *testing.T) {
	e := newEnv(t)
	const sample = `{"events":[
	  {"id":"7d0b6c1e-2f7e-4a0b-8a53-0c5b1f3f9a10","name":"app_opened","sessionId":"c1a5f0c2-6a52-4c39-9a7a-4f1d2b8e7f33","seq":1,"occurredAt":"2026-12-28T08:00:00.120Z","properties":{}},
	  {"id":"0e9f4b57-9a0c-4b39-b0f7-6d2f7d1c5e21","name":"screen_viewed","sessionId":"c1a5f0c2-6a52-4c39-9a7a-4f1d2b8e7f33","seq":2,"occurredAt":"2026-12-28T08:00:00.480Z","properties":{"screen":"home"}}]}`
	rec := e.do("/v1/events", sample, headers())
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != `{"accepted":2,"duplicates":0,"rejected":[]}` {
		t.Fatalf("%d %s", rec.Code, got)
	}
	got := e.query(`SELECT name || ' ' || source || ' ' || installation_id || ' ' || session_id || ' ' || seq || ' ' || properties || ' ' || occurred_at FROM events ORDER BY seq`)
	want := fmt.Sprintf(`screen_viewed client %s %s 2 {"screen":"home"} %d`, install, session, start.Add(-520*time.Millisecond).UnixMilli())
	if len(got) != 2 || got[1] != want {
		t.Errorf("rows %q, want second %q", got, want)
	}

	rec = e.do("/v1/events", `{"events":[
	  {"id":"7d0b6c1e-2f7e-4a0b-8a53-0c5b1f3f9a11","name":"app_opened","sessionId":"c1a5f0c2-6a52-4c39-9a7a-4f1d2b8e7f33","seq":3,"occurredAt":"2026-12-28T08:00:00Z"},
	  {"id":"0E9F4B57-9A0C-4B39-B0F7-6D2F7D1C5E22","name":"nope","sessionId":"c1a5f0c2-6a52-4c39-9a7a-4f1d2b8e7f33","seq":4,"occurredAt":"2026-12-28T15:00:00+07:00"}]}`, headers())
	want = `{"accepted":1,"duplicates":0,"rejected":[{"id":"0E9F4B57-9A0C-4B39-B0F7-6D2F7D1C5E22","reason":"unknown_event"}]}`
	if got := strings.TrimSpace(rec.Body.String()); got != want || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("%s", got)
	}
}

func TestPost_ASecondSendOfAnIDIsADuplicate(t *testing.T) {
	e := newEnv(t)
	if r := e.send(headers(), e.opened(1, session), e.opened(1, session)); r.Accepted != 1 || r.Duplicates != 1 {
		t.Errorf("same batch: %+v", r)
	}
	again := e.opened(1, otherSession)
	again.ID = strings.ToUpper(again.ID)
	if r := e.send(headers(), again); r.Accepted != 0 || r.Duplicates != 1 || e.count() != 1 {
		t.Errorf("resend: %+v, %d rows", r, e.count())
	}
}

func TestPost_ParallelResendsStoreAnEventOnce(t *testing.T) {
	e := newEnv(t)
	batch := []event{e.opened(1, session), e.opened(2, session)}
	var wg sync.WaitGroup
	var mu sync.Mutex
	accepted := 0
	for range 20 {
		wg.Go(func() {
			r := e.send(headers(), batch...)
			mu.Lock()
			accepted += r.Accepted
			mu.Unlock()
		})
	}
	wg.Wait()
	if accepted != 2 || e.count() != 2 {
		t.Errorf("accepted %d, rows %d", accepted, e.count())
	}
}

func TestPost_ABadEventIsRejectedAndTheOthersAreStored(t *testing.T) {
	cases := []struct {
		name  string
		props map[string]any
		want  string // "" = accepted
	}{
		{events.ScreenViewed, map[string]any{"screen": "details", "pokemonId": 25}, ""},
		{events.ScreenViewed, map[string]any{"screen": "transactions"}, ""},
		{events.PushOpened, map[string]any{"topic": "random-pokemon-dev"}, ""},
		{events.PushOpened, map[string]any{"messageId": "0194a0b1-2c3d-7e4f-8a5b-6c7d8e9f0a1b"}, ""},
		{"swiped", nil, "unknown_event"},
		{events.LoggedIn, nil, "unknown_event"},   // only the server records it
		{events.InAppShown, nil, "unknown_event"}, // api.md §15.4
		{events.AppOpened, map[string]any{"screen": "home"}, "invalid_properties"},
		{events.ScreenViewed, nil, "invalid_properties"},
		{events.ScreenViewed, map[string]any{"screen": "nowhere"}, "invalid_properties"},
		{events.ScreenViewed, map[string]any{"screen": 1}, "invalid_properties"},
		{events.ScreenViewed, map[string]any{"screen": nil}, "invalid_properties"},
		{events.ScreenViewed, map[string]any{"screen": "home", "email": "a@b.c"}, "invalid_properties"},
		{events.ScreenViewed, map[string]any{"screen": "home", "pokemonId": 25}, "invalid_properties"},
		{events.ScreenViewed, map[string]any{"screen": "details", "pokemonId": "25"}, "invalid_properties"},
		{events.ScreenViewed, map[string]any{"screen": "details", "pokemonId": 2.5}, "invalid_properties"},
		{events.ScreenViewed, map[string]any{"screen": "details", "pokemonId": 0}, "invalid_properties"},
		{events.ScreenViewed, map[string]any{"screen": "details", "pokemonId": nil}, "invalid_properties"},
		{events.PushOpened, nil, "invalid_properties"},
		{events.PushOpened, map[string]any{"topic": "a b"}, "invalid_properties"},
		{events.PushOpened, map[string]any{"topic": "ash@example.com"}, "invalid_properties"},
		{events.PushOpened, map[string]any{"messageId": "hello"}, "invalid_properties"},
		{events.PushOpened, map[string]any{"title": "x"}, "invalid_properties"},
		{events.PushOpened, map[string]any{"topic": "t", "messageId": "0194a0b1-2c3d-7e4f-8a5b-6c7d8e9f0a1b"}, "invalid_properties"},
	}
	e := newEnv(t)
	for i, c := range cases {
		r := e.send(headers(), e.event(i+1, c.name, c.props), e.opened(1000+i, session))
		switch {
		case c.want == "" && (r.Accepted != 2 || len(r.Rejected) != 0):
			t.Errorf("%s %v: %+v", c.name, c.props, r)
		case c.want != "" && (r.Accepted != 1 || len(r.Rejected) != 1 || r.Rejected[0] != events.Rejected{ID: eventID(i + 1), Reason: c.want}):
			t.Errorf("%s %v: %+v, want %s", c.name, c.props, r, c.want)
		}
	}
	rec := e.do("/v1/events", `{"events":[{"id":"`+eventID(999)+`","name":"app_opened","sessionId":"`+session+`","seq":1,"occurredAt":"2026-12-28T08:00:00Z","properties":"x"}]}`, headers())
	if !strings.Contains(rec.Body.String(), "invalid_properties") {
		t.Errorf("properties not an object: %d %s", rec.Code, rec.Body)
	}
}

func TestPost_OldEventsAreRejectedAndFutureTimesReplaced(t *testing.T) {
	e := newEnv(t)
	at := func(n int, d time.Duration) event {
		v := e.opened(n, session)
		v.OccurredAt = start.Add(d).Format(time.RFC3339Nano)
		return v
	}
	r := e.send(headers(), at(1, -events.MaxAge-time.Second), at(2, -events.MaxAge), at(3, events.MaxFuture), at(4, events.MaxFuture+time.Second))
	if r.Accepted != 3 || len(r.Rejected) != 1 || r.Rejected[0] != (events.Rejected{ID: eventID(1), Reason: "too_old"}) {
		t.Fatalf("%+v", r)
	}
	got := e.query("SELECT occurred_at FROM events ORDER BY id")
	want := []string{
		fmt.Sprint(start.Add(-events.MaxAge).UnixMilli()), fmt.Sprint(start.Add(events.MaxFuture).UnixMilli()), fmt.Sprint(start.UnixMilli()),
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("times %v, want %v", got, want)
	}
}

func TestPost_AMalformedRequestStoresNothing(t *testing.T) {
	e := newEnv(t)
	many := make([]event, events.MaxBatch+1)
	for i := range many {
		many[i] = e.opened(i+1, session)
	}
	errorCode(t, e.post(headers(), many...), http.StatusBadRequest, "invalid_body")
	errorCode(t, e.post(headers()), http.StatusBadRequest, "invalid_body")
	errorCode(t, e.do("/v1/events", `{}`, headers()), http.StatusBadRequest, "invalid_body")
	errorCode(t, e.do("/v1/events", `nope`, headers()), http.StatusBadRequest, "invalid_body")
	errorCode(t, e.do("/v1/events", `{"events":["`+strings.Repeat("a", httpx.MaxBodyBytes)+`"]}`, headers()), http.StatusRequestEntityTooLarge, "payload_too_large")
	for field, change := range map[string]func(*event){
		"id": func(v *event) { v.ID = "1" }, "sessionId": func(v *event) { v.SessionID = "" }, "name": func(v *event) { v.Name = "" },
		"seq": func(v *event) { v.Seq = 0 }, "occurredAt": func(v *event) { v.OccurredAt = "yesterday" },
	} {
		bad := e.opened(2, session)
		change(&bad)
		rec := e.post(headers(), e.opened(1, session), bad)
		errorCode(t, rec, http.StatusBadRequest, "invalid_body")
		if !strings.Contains(rec.Body.String(), `"fields":["events[1].`+field+`"]`) {
			t.Errorf("%s: %s", field, rec.Body)
		}
	}
	for _, id := range []string{"", "not-a-uuid"} {
		errorCode(t, e.post(headers(httpx.HeaderInstallationID, id), e.opened(1, session)), http.StatusBadRequest, "invalid_parameter")
	}
	if e.count() != 0 {
		t.Errorf("%d rows", e.count())
	}
	if r := e.send(headers(), many[:events.MaxBatch]...); r.Accepted != events.MaxBatch {
		t.Errorf("30 events: %+v", r)
	}
}

func TestPost_FlagOffIs403(t *testing.T) {
	e := newEnv(t)
	_, token := e.user(1)
	e.setTracking(false)
	errorCode(t, e.post(headers(), e.opened(1, session)), http.StatusForbidden, "feature_disabled")
	errorCode(t, e.post(headers(bearer(token)...), e.opened(1, session)), http.StatusForbidden, "feature_disabled")
	if e.count() != 0 {
		t.Errorf("%d rows", e.count())
	}
}

func TestPost_ABadOrExpiredTokenIs401AndWritesNothing(t *testing.T) {
	e := newEnv(t)
	_, token := e.user(1)
	e.send(headers(), e.opened(1, session))
	errorCode(t, e.post(headers(bearer("garbage")...), e.opened(2, session)), http.StatusUnauthorized, "unauthorized")
	e.clk.Advance(time.Hour)
	errorCode(t, e.post(headers(bearer(token)...), e.opened(2, session)), http.StatusUnauthorized, "token_expired")
	if e.count() != 1 || e.userOf(1) != "" {
		t.Errorf("%d rows, user %q", e.count(), e.userOf(1))
	}
}

func TestPost_ADeletedAccountIs401AndWritesNothing(t *testing.T) {
	e := newEnv(t)
	id, token := e.user(1)
	e.send(headers(bearer(token)...), e.opened(1, session))
	if _, err := e.db.DeleteUser(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if e.count() != 0 {
		t.Errorf("events of a deleted account kept: %d", e.count())
	}
	errorCode(t, e.post(headers(bearer(token)...), e.opened(2, session)), http.StatusUnauthorized, "unauthorized")
	if e.count() != 0 {
		t.Errorf("%d rows", e.count())
	}
}

func TestPost_ATokenClaimsOnlyTheUnownedEventsOfTheSameSessionAndInstallation(t *testing.T) {
	e := newEnv(t)
	ash, ashToken := e.user(1)
	misty, mistyToken := e.user(2)
	e.send(headers(), e.opened(1, session), e.opened(2, otherSession))
	e.send(headers(httpx.HeaderInstallationID, otherInstall), e.opened(3, session))
	e.send(headers(bearer(ashToken)...), e.opened(4, session))
	for n, want := range map[int]string{1: ash, 2: "", 3: "", 4: ash} {
		if got := e.userOf(n); got != want {
			t.Errorf("event %d: user %q, want %q", n, got, want)
		}
	}
	// Another account in the same session takes over nothing, not even by resending.
	e.send(headers(bearer(mistyToken)...), e.opened(1, session), e.opened(5, session))
	for n, want := range map[int]string{1: ash, 4: ash, 5: misty} {
		if got := e.userOf(n); got != want {
			t.Errorf("event %d: user %q, want %q", n, got, want)
		}
	}
	// The session now has two users: a later anonymous event is nobody's.
	e.send(headers(), e.opened(6, session))
	if got := e.userOf(6); got != "" {
		t.Errorf("ambiguous session: %q", got)
	}
}

func TestPost_ALateAnonymousEventGoesToTheUserOfItsSession(t *testing.T) {
	e := newEnv(t)
	ash, token := e.user(1)
	e.send(headers(bearer(token)...), e.opened(1, session))
	e.send(headers(), e.opened(2, session), e.opened(3, otherSession))
	e.send(headers(httpx.HeaderInstallationID, otherInstall), e.opened(4, session))
	for n, want := range map[int]string{2: ash, 3: "", 4: ""} {
		if got := e.userOf(n); got != want {
			t.Errorf("event %d: user %q, want %q", n, got, want)
		}
	}
}

func (e *env) google(name string, h map[string]string) *httptest.ResponseRecorder {
	return e.do("/v1/auth/google", `{"idToken":"tok-`+name+`"}`, h)
}

func TestSignIn_RecordsRegistrationAndLoginAndClaimsTheSession(t *testing.T) {
	e := newEnv(t)
	e.setTracking(false) // server events do not depend on the apps' switch
	e.setTracking(true)
	e.send(headers(), e.opened(1, session))
	e.setTracking(false)
	h := headers(httpx.HeaderSessionID, session)
	for range 2 {
		if rec := e.google("ash", h); rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
	}
	ids := e.query("SELECT id FROM users")
	got := e.query(`SELECT name || ' ' || source || ' ' || user_id || ' ' || installation_id || ' ' || session_id || ' ' || properties FROM events WHERE source = 'server' ORDER BY id`)
	tail := " server " + ids[0] + " " + install + " " + session + " {}"
	want := []string{"user_registered" + tail, "logged_in" + tail, "logged_in" + tail}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("events %q, want %q", got, want)
	}
	if u := e.userOf(1); u != ids[0] {
		t.Errorf("anonymous event of the session: user %q", u)
	}
}

func TestSignIn_WithoutHeadersStillRecords(t *testing.T) {
	e := newEnv(t)
	if rec := e.google("ash", nil); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	got := e.query(`SELECT name FROM events WHERE user_id IS NOT NULL AND installation_id IS NULL AND session_id IS NULL ORDER BY id`)
	if strings.Join(got, ",") != "user_registered,logged_in" {
		t.Errorf("%v", got)
	}
}

type failingLog struct {
	svc  *events.Service
	fail string
}

func (f failingLog) record(ctx context.Context, tx *sql.Tx, name string, do func(context.Context, *sql.Tx, string) error, userID string) error {
	if err := do(ctx, tx, userID); err != nil {
		return err
	}
	if f.fail == name { // after the insert, so the rollback has something to undo
		return errors.New("boom")
	}
	return nil
}

func (f failingLog) UserRegistered(ctx context.Context, tx *sql.Tx, id string) error {
	return f.record(ctx, tx, events.UserRegistered, f.svc.UserRegistered, id)
}

func (f failingLog) LoggedIn(ctx context.Context, tx *sql.Tx, id string) error {
	return f.record(ctx, tx, events.LoggedIn, f.svc.LoggedIn, id)
}

func TestSignIn_AFailedTransactionLeavesNeitherTheRowNorTheEvent(t *testing.T) {
	e := newEnv(t)
	e.auth.EnableActivityLog(failingLog{e.svc, events.UserRegistered})
	errorCode(t, e.google("ash", nil), http.StatusInternalServerError, "internal_error")
	if n := len(e.query("SELECT id FROM users")) + e.count(); n != 0 {
		t.Fatalf("failed registration left %d rows", n)
	}
	e.auth.EnableActivityLog(failingLog{e.svc, events.LoggedIn})
	errorCode(t, e.google("ash", nil), http.StatusInternalServerError, "internal_error")
	got := e.query("SELECT name FROM events")
	if n := len(e.query("SELECT id FROM sessions")); n != 0 || strings.Join(got, ",") != "user_registered" {
		t.Errorf("failed sign-in left %d sessions, events %v", n, got)
	}
}

func TestSignIn_AFailedRegistrationRecordsNothing(t *testing.T) {
	e := newEnv(t)
	id, _ := e.user(1) // owns u1@example.com without the Google identity
	_ = id
	errorCode(t, e.google("u1", headers()), http.StatusConflict, "account_conflict")
	if e.count() != 0 {
		t.Errorf("%d events", e.count())
	}
}

func TestRecord_RefusesUndeclaredNamesAndFreeText(t *testing.T) {
	e := newEnv(t)
	record := func(ev events.Event) error {
		return e.db.InTx(t.Context(), func(tx *sql.Tx) error { return e.svc.Record(t.Context(), tx, ev) })
	}
	for _, bad := range []events.Event{
		{Name: "nope"}, {Name: events.AppOpened},
		{Name: events.LoggedIn, Properties: map[string]any{"email": "x"}},
		{Name: events.ChatbotAsked, Properties: map[string]any{"intent": "what does pikachu evolve into"}},
		{Name: events.ChatbotAsked, Properties: map[string]any{"intent": "ash@example.com"}},
		{Name: events.QuizAnswered, Properties: map[string]any{"credit": []int{1}}},
	} {
		if err := record(bad); err == nil {
			t.Errorf("%s %v accepted", bad.Name, bad.Properties)
		}
	}
	if err := record(events.Event{Name: events.QuizAnswered, Properties: map[string]any{"result": "correct", "credit": int64(10)}}); err != nil {
		t.Fatal(err)
	}
	if got := e.query("SELECT properties FROM events"); len(got) != 1 || got[0] != `{"credit":10,"result":"correct"}` {
		t.Errorf("%v", got)
	}
}

func TestCleanup_DeletesEventsOlderThan90Days(t *testing.T) {
	e := newEnv(t)
	e.send(headers(), e.opened(1, session))
	e.clk.Advance(time.Millisecond)
	e.send(headers(), e.opened(2, session))
	e.clk.Advance(events.Retention)
	n, err := e.svc.CleanupExpired(t.Context())
	if err != nil || n != 1 {
		t.Fatalf("%d, %v", n, err)
	}
	if got := e.query("SELECT id FROM events"); len(got) != 1 || got[0] != eventID(2) {
		t.Errorf("%v", got)
	}
}
