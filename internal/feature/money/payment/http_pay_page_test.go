package payment_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/server"
)

const (
	baseURL = "https://pay.test"
	reqA    = "5b7f3c0e-0d0a-4d0e-8a53-7a1d2c33b7a1"
	reqB    = "5b7f3c0e-0d0a-4d0e-8a53-7a1d2c33b7b2"
)

type clockAt struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clockAt) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clockAt) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type tokenIsUser struct{}

func (tokenIsUser) Authenticate(_ context.Context, token string) (auth.Principal, error) {
	if token == "" {
		return auth.Principal{}, auth.ErrUnauthorized
	}
	return auth.Principal{UserID: token}, nil
}

type flagSet map[string]bool

func (f flagSet) Enabled(_ context.Context, key string, _ flags.Subject) bool { return f[key] }

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// randomParts of a log line have digits of their own, which may spell a secret by chance.
var randomParts = regexp.MustCompile(`"(time|requestId)":"[^"]*"`)

// text is what was logged, without randomParts.
func (l *lockedBuffer) text() string { return randomParts.ReplaceAllString(l.String(), "") }

type env struct {
	t       *testing.T
	path    string
	db      *db.DB
	clk     *clockAt
	credits *credit.Service
	svc     *payment.Service
	handler http.Handler
	flags   flagSet
	logs    *lockedBuffer
	secret  string
	prod    bool // the page offers no test cards
}

func newEnv(t *testing.T, users ...string) *env {
	t.Helper()
	e := &env{
		t: t, path: filepath.Join(t.TempDir(), "t.db"), clk: &clockAt{now: time.Date(2027, 1, 20, 8, 0, 0, 0, time.UTC)},
		flags: flagSet{flags.Topup: true}, logs: &lockedBuffer{}, secret: "0123456789abcdef0123456789abcdef",
	}
	e.start()
	for _, id := range users {
		if err := e.db.CreateUser(t.Context(), db.NewUser{ID: id, Email: id + "@example.com", DisplayName: id, CreatedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

// start opens the database and wires everything, as a (re)started server does.
func (e *env) start() {
	e.t.Helper()
	d, err := db.Open(e.t.Context(), e.path)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = d.Close() })
	if err := d.Migrate(e.t.Context()); err != nil {
		e.t.Fatal(err)
	}
	log := slog.New(slog.NewJSONHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e.db = d
	e.credits = credit.NewService(d, 20, e.clk, log)
	gateway := payment.NewVirtualGateway(d, e.clk, log)
	var offered payment.TestCards
	if !e.prod {
		offered = gateway
	}
	e.svc = payment.NewService(d, gateway, e.credits, events.NewService(d, e.clk),
		payment.Config{BaseURL: baseURL, LinkSecret: []byte(e.secret)}, e.clk, log)
	e.handler = server.NewHandler(log, d, payment.NewHandler(e.svc, tokenIsUser{}, e.flags, log).Register,
		payment.NewPayPage(e.svc, offered, false, e.clk, log).Register)
}

func (e *env) count(query string, args ...any) int64 {
	e.t.Helper()
	var n int64
	if err := e.db.Read.QueryRowContext(e.t.Context(), query, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *env) set(query string, args ...any) {
	e.t.Helper()
	if _, err := e.db.Write.ExecContext(e.t.Context(), query, args...); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) balance(user string) int64 {
	e.t.Helper()
	a, err := e.credits.Balance(e.t.Context(), user)
	if err != nil {
		e.t.Fatal(err)
	}
	return a.Balance
}

func (e *env) api(user, method, path, body string) (*httptest.ResponseRecorder, map[string]any) {
	e.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if user != "" {
		r.Header.Set("Authorization", "Bearer "+user)
	}
	w := httptest.NewRecorder()
	e.handler.ServeHTTP(w, r)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		e.t.Fatal(method, path, w.Code, w.Body.String())
	}
	return w, out
}

// buy creates a payment and returns its id and page path.
func (e *env) buy(user, request, product string) (id, page string) {
	e.t.Helper()
	w, out := e.api(user, "POST", "/v1/payments/orders", `{"requestId":"`+request+`","productId":"`+product+`"}`)
	if w.Code != http.StatusCreated {
		e.t.Fatal(w.Code, w.Body.String())
	}
	u := out["checkoutUrl"].(string)
	if !strings.HasPrefix(u, baseURL+"/pay/") {
		e.t.Fatal(u)
	}
	return out["payment"].(map[string]any)["id"].(string), strings.TrimPrefix(u, baseURL)
}

func (e *env) status(user, id string) map[string]any {
	e.t.Helper()
	w, out := e.api(user, "GET", "/v1/payments/orders/"+id, "")
	if w.Code != http.StatusOK {
		e.t.Fatal(w.Code, w.Body.String())
	}
	return out["payment"].(map[string]any)
}

func (e *env) get(path, lang string) (int, string) {
	e.t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Header.Set("Accept-Language", lang)
	w := httptest.NewRecorder()
	e.handler.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

var (
	csrfField    = regexp.MustCompile(`name="csrf" value="([^"]+)"`)
	versionField = regexp.MustCompile(`name="v" value="(\d+)"`)
)

// form loads the page and returns its hidden fields.
func (e *env) form(path string) url.Values {
	e.t.Helper()
	code, body := e.get(path, "en")
	c := csrfField.FindStringSubmatch(body)
	if code != http.StatusOK || c == nil {
		e.t.Fatal("no form", code, body)
	}
	v := url.Values{"csrf": {c[1]}}
	if m := versionField.FindStringSubmatch(body); m != nil {
		v.Set("v", m[1])
	}
	return v
}

func (e *env) post(path string, form url.Values, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// What a browser sends for our own form under Referrer-Policy: no-referrer.
	r.Header.Set("Origin", "null")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	e.handler.ServeHTTP(w, r)
	return w
}

type card struct{ number, holder, expiry, cvv string }

var (
	cardOK       = card{"9999 0000 0000 0103", "TEST SUCCESS", "12/40", "123"}
	cardDeclined = card{"9999000000000202", "TEST DECLINED", "12/40", "234"}
	cardNoFunds  = card{"9999000000000301", "TEST NO FUNDS", "12/40", "345"}
	cardExpired  = card{"9999000000000400", "TEST EXPIRED", "01/20", "456"}
	cardOTP      = card{"9999-0000-0000-0509", "test otp", "12/2040", "567"}
	cardSlow     = card{"9999000000000608", "TEST SLOW", "12/40", "678"}
	cardRenewal  = card{"9999000000000707", "TEST RENEWAL FAILS", "12/40", "789"}
	cardMonth    = card{"9999000000000806", "TEST ONE MONTH", "12/40", "890"}
)

func (c card) fill(v url.Values) url.Values {
	out := url.Values{"action": {"card"}, "number": {c.number}, "holder": {c.holder}, "expiry": {c.expiry}, "cvv": {c.cvv}}
	for k := range v {
		out[k] = v[k]
	}
	return out
}

// send fills the form of the page as it is now and follows the redirect.
func (e *env) send(path string, extra url.Values) string {
	e.t.Helper()
	v := e.form(path)
	for k := range extra {
		v[k] = extra[k]
	}
	w := e.post(path, v)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "?" {
		e.t.Fatal(w.Code, w.Header().Get("Location"), w.Body.String())
	}
	_, body := e.get(path, "en")
	return body
}

func (e *env) payWith(path string, c card) string { return e.send(path, c.fill(nil)) }

func (e *env) code(path, code string) string {
	return e.send(path, url.Values{"action": {"code"}, "code": {code}})
}

func (e *env) job() (int64, int) {
	e.t.Helper()
	expired, finished, err := e.svc.RunOnce(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	return expired, finished
}

func has(t *testing.T, body string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(body, p) {
			t.Fatalf("page lacks %q:\n%s", p, body)
		}
	}
}

// paidOnce checks that exactly one charge of 25.000 and one credit of 300 exist.
func (e *env) paidOnce(user, id string) {
	e.t.Helper()
	if n := e.count("SELECT COUNT(*) FROM virtual_card_entries WHERE kind = 'charge' AND status = 'succeeded'"); n != 1 {
		e.t.Fatal("card charges", n)
	}
	if n := e.count("SELECT COUNT(*) FROM payment_transactions WHERE status = 'succeeded' AND order_ref = 'payment:' || ?", id); n != 1 {
		e.t.Fatal("transactions", n)
	}
	if n := e.count("SELECT COUNT(*) FROM credit_entries WHERE reason = 'topup' AND amount = 300"); n != 1 {
		e.t.Fatal("credit entries", n)
	}
	if b := e.balance(user); b != 320 {
		e.t.Fatal("balance", b)
	}
	if n := e.count("SELECT COUNT(*) FROM events WHERE name = 'payment_succeeded' AND user_id = ?", user); n != 1 {
		e.t.Fatal("events", n)
	}
	p := e.status(user, id)
	if p["status"] != "succeeded" || p["creditBalance"] != 320.0 {
		e.t.Fatal(p)
	}
}

func TestStore_ListsOnlyWhatIsOnSale(t *testing.T) {
	e := newEnv(t, "u1")
	w, out := e.api("u1", "GET", "/v1/payments/products", "")
	if w.Code != 200 || len(out["creditPacks"].([]any)) != 3 || len(out["plans"].([]any)) != 0 || len(out["benefits"].([]any)) != 0 {
		t.Fatal(w.Code, w.Body.String())
	}
	has(t, w.Body.String(), `{"id":"credit_300","credits":300,"priceVnd":25000}`)
	delete(e.flags, flags.Topup)
	e.flags[flags.Subscription] = true
	w, out = e.api("u1", "GET", "/v1/payments/products", "")
	if len(out["creditPacks"].([]any)) != 0 || len(out["plans"].([]any)) != 2 || len(out["benefits"].([]any)) != 5 {
		t.Fatal(w.Body.String())
	}
	has(t, w.Body.String(), `{"key":"app_icons","platforms":["ios"],"values":{"free":0,"monthly":2,"yearly":-1}}`)
	if w, _ := e.api("", "GET", "/v1/payments/products", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
}

func TestCreate_Contract(t *testing.T) {
	e := newEnv(t, "u1", "u2")
	id, page := e.buy("u1", reqA, "credit_300")
	p := e.status("u1", id)
	want := map[string]any{
		"id": id, "productId": "credit_300", "amountVnd": 25000.0, "status": "pending", "lastFailureCode": nil,
		"creditBalance": nil, "createdAt": "2027-01-20T08:00:00Z", "expiresAt": "2027-01-20T08:15:00Z",
	}
	if len(p) != len(want) {
		t.Fatal(p)
	}
	for k, v := range want {
		if got, ok := p[k]; !ok || got != v {
			t.Fatal(k, got)
		}
	}
	// The same requestId again: the same payment and link, whatever the product says.
	w, out := e.api("u1", "POST", "/v1/payments/orders", `{"requestId":"`+strings.ToUpper(reqA)+`","productId":"credit_100"}`)
	if w.Code != 200 || out["checkoutUrl"] != baseURL+page || out["payment"].(map[string]any)["productId"] != "credit_300" {
		t.Fatal(w.Code, w.Body.String())
	}
	// Per user.
	if other, otherPage := e.buy("u2", reqA, "credit_300"); other == id || otherPage == page {
		t.Fatal(other)
	}
	for path, user := range map[string]string{"/v1/payments/orders/" + id: "u2", "/v1/payments/orders/nope": "u1", "/v1/payments/orders/" + reqB: "u1"} {
		if w, _ := e.api(user, "GET", path, ""); w.Code != 404 {
			t.Fatal(path, w.Code)
		}
	}
	for body, want := range map[string]struct {
		code int
		err  string
	}{
		`{"requestId":"x","productId":"credit_100"}`: {400, "invalid_body"},
		`{"requestId":"` + reqB + `"}`:               {400, "invalid_body"},
		`{`:                                          {400, "invalid_body"},
		`{"requestId":"` + reqB + `","productId":"nope"}`:    {400, "invalid_parameter"},
		`{"requestId":"` + reqB + `","productId":"monthly"}`: {403, "feature_disabled"},
	} {
		w, out := e.api("u1", "POST", "/v1/payments/orders", body)
		if w.Code != want.code || out["error"].(map[string]any)["code"] != want.err {
			t.Fatal(body, w.Code, w.Body.String())
		}
	}
	e.flags[flags.Subscription] = true
	if w, out := e.api("u2", "POST", "/v1/payments/orders", `{"requestId":"`+reqB+`","productId":"yearly"}`); w.Code != 201 ||
		out["payment"].(map[string]any)["amountVnd"] != 990000.0 {
		t.Fatal(w.Code, w.Body.String())
	}
	// Selling off: no new payment, but the open one can be read and paid.
	delete(e.flags, flags.Topup)
	if w, _ := e.api("u1", "POST", "/v1/payments/orders", `{"requestId":"`+reqB+`","productId":"credit_100"}`); w.Code != 403 {
		t.Fatal(w.Code)
	}
	e.payWith(page, cardOK)
	e.paidOnce("u1", id)
	for _, path := range []string{"/v1/payments/orders/" + id, "/v1/payments/products"} {
		if w, _ := e.api("", "GET", path, ""); w.Code != 401 {
			t.Fatal(path, w.Code)
		}
	}
}

func TestCreate_SameRequestIDInParallelMakesOnePayment(t *testing.T) {
	e := newEnv(t, "u1")
	var wg sync.WaitGroup
	urls := make([]string, 20)
	created := make([]bool, 20)
	for i := range urls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, isNew, err := e.svc.Create(context.Background(), "u1", reqA, "credit_100")
			if err != nil {
				t.Error(err)
			}
			urls[i], created[i] = out.CheckoutURL, isNew
		}()
	}
	wg.Wait()
	news := 0
	for i := range urls {
		if created[i] {
			news++
		}
		if urls[i] != urls[0] {
			t.Fatal(urls)
		}
	}
	if news != 1 || e.count("SELECT COUNT(*) FROM payments") != 1 {
		t.Fatal(news)
	}
}

func TestCreate_NewSigningKeyGivesAWorkingLink(t *testing.T) {
	e := newEnv(t, "u1")
	_, old := e.buy("u1", reqA, "credit_100")
	e.secret = strings.Repeat("z", 32)
	e.start()
	w, out := e.api("u1", "POST", "/v1/payments/orders", `{"requestId":"`+reqA+`","productId":"credit_100"}`)
	page := strings.TrimPrefix(out["checkoutUrl"].(string), baseURL)
	if w.Code != 200 || page == old {
		t.Fatal(w.Code, page)
	}
	if code, _ := e.get(page, "en"); code != 200 {
		t.Fatal(code)
	}
	if code, _ := e.get(old, "en"); code != 404 {
		t.Fatal(code)
	}
}

func TestPage_EveryVirtualCard(t *testing.T) {
	for _, tc := range []struct {
		name    string
		card    card
		failure string // "" = paid
		text    string
	}{
		{"success", cardOK, "", ""},
		{"declined", cardDeclined, "card_declined", "The card was declined."},
		{"no funds", cardNoFunds, "insufficient_funds", "not enough money"},
		{"expired", cardExpired, "card_expired", "The card has expired."},
		{"one-time code", cardOTP, "", ""},
		{"slow", cardSlow, "", ""},
		{"renewal fails later", cardRenewal, "", ""},
		{"one month", cardMonth, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, "u1")
			id, page := e.buy("u1", reqA, "credit_300")
			body := e.payWith(page, tc.card)
			switch tc.card {
			case cardOTP:
				has(t, body, "One-time code", `name="code"`, "Use another card")
				if e.status("u1", id)["status"] != "pending" || e.count("SELECT COUNT(*) FROM payment_transactions") != 0 {
					t.Fatal("charged before the code")
				}
				body = e.code(page, " 246810 ")
			case cardSlow:
				has(t, body, `http-equiv="refresh" content="3"`, "Processing")
				if e.status("u1", id)["status"] != "processing" {
					t.Fatal(e.status("u1", id))
				}
				e.clk.add(payment.SlowDelay - time.Millisecond)
				if _, n := e.job(); n != 0 {
					t.Fatal("finished too early")
				}
				e.clk.add(time.Millisecond)
				if _, n := e.job(); n != 1 {
					t.Fatal("not finished")
				}
				_, body = e.get(page, "en")
			}
			if tc.failure == "" {
				has(t, body, "Payment successful", "300 credit added.", "You can close this page to return to the app.")
				e.paidOnce("u1", id)
				return
			}
			has(t, body, tc.text, `name="number"`, "Tries left: 10")
			p := e.status("u1", id)
			if p["status"] != "pending" || p["lastFailureCode"] != tc.failure || p["creditBalance"] != nil {
				t.Fatal(p)
			}
			if e.balance("u1") != 20 || e.count("SELECT COUNT(*) FROM payment_transactions WHERE status = 'failed' AND failure_code = ?", tc.failure) != 1 ||
				e.count("SELECT COUNT(*) FROM events WHERE name = 'payment_failed' AND json_extract(properties, '$.failureCode') = ?", tc.failure) != 1 {
				t.Fatal("failure not recorded")
			}
			// Trying again with another card pays.
			has(t, e.payWith(page, cardOK), "Payment successful")
			e.paidOnce("u1", id)
			if p := e.status("u1", id); p["lastFailureCode"] != nil {
				t.Fatal(p)
			}
		})
	}
}

func TestPage_PayingTwiceChargesAndCreditsOnce(t *testing.T) {
	e := newEnv(t, "u1")
	id, page := e.buy("u1", reqA, "credit_300")
	tab1, tab2 := e.form(page), e.form(page)
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, v := cardOK, tab1
			if i%2 == 1 { // another tab, another card
				c, v = cardRenewal, tab2
			}
			if w := e.post(page, c.fill(v)); w.Code != http.StatusSeeOther {
				t.Error(w.Code)
			}
		}()
	}
	wg.Wait()
	e.paidOnce("u1", id)
	// A late tab changes nothing either, cancel included.
	e.post(page, cardOK.fill(tab1))
	e.post(page, url.Values{"csrf": tab1["csrf"], "action": {"cancel"}})
	e.paidOnce("u1", id)
}

func TestPage_DoublePressOfADeclinedCardCountsOnce(t *testing.T) {
	e := newEnv(t, "u1")
	_, page := e.buy("u1", reqA, "credit_300")
	v := e.form(page)
	e.post(page, cardDeclined.fill(v))
	e.post(page, cardDeclined.fill(v))
	if e.count("SELECT COUNT(*) FROM payment_transactions") != 1 || e.count("SELECT failures FROM payments") != 1 {
		t.Fatal("counted twice")
	}
}

func TestExpiry(t *testing.T) {
	e := newEnv(t, "u1")
	id, page := e.buy("u1", reqA, "credit_300")
	v := e.form(page)
	e.clk.add(payment.PaymentTTL)
	// Expired at once, before the job has written it.
	if e.status("u1", id)["status"] != "expired" {
		t.Fatal(e.status("u1", id))
	}
	e.post(page, cardOK.fill(v))
	e.post(page, url.Values{"csrf": v["csrf"], "action": {"cancel"}})
	if n, _ := e.job(); n != 1 {
		t.Fatal(n)
	}
	code, body := e.get(page, "en")
	if code != 200 || strings.Contains(body, "<form") {
		t.Fatal(code, body)
	}
	has(t, body, "This payment has expired", "close this page")
	if e.status("u1", id)["status"] != "expired" || e.count("SELECT COUNT(*) FROM virtual_card_entries WHERE kind = 'charge'") != 0 {
		t.Fatal("charged after expiry")
	}
	e.clk.add(24 * time.Hour) // the link itself dies a day later
	if code, _ := e.get(page, "en"); code != 404 {
		t.Fatal(code)
	}
	if e.status("u1", id)["status"] != "expired" {
		t.Fatal("the app can still read it")
	}
}

// Paying and expiring at the same moment: exactly one of the two happens.
func TestExpiry_AgainstPayingHasOneWinner(t *testing.T) {
	for i := range 20 {
		e := newEnv(t, "u1")
		id, page := e.buy("u1", reqA, "credit_300")
		v := e.form(page)
		e.clk.add(payment.PaymentTTL - time.Millisecond)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); e.post(page, cardOK.fill(v)) }()
		go func() {
			defer wg.Done()
			e.clk.add(time.Duration(i%2) * time.Millisecond)
			_, _, _ = e.svc.RunOnce(context.Background())
		}()
		wg.Wait()
		switch status := e.status("u1", id)["status"]; status {
		case "succeeded":
			e.paidOnce("u1", id)
		case "expired", "pending":
			if e.count("SELECT COUNT(*) FROM payment_transactions") != 0 || e.balance("u1") != 20 {
				t.Fatal("charged and", status)
			}
		default:
			t.Fatal(status)
		}
	}
}

func TestProcessing_GoesOnAfterRestartAndPastExpiry(t *testing.T) {
	e := newEnv(t, "u1")
	id, page := e.buy("u1", reqA, "credit_300")
	v := e.form(page)
	e.clk.add(payment.PaymentTTL - time.Second) // submitted in time, finished after expiresAt
	e.payWith(page, cardSlow)
	// Nothing can touch it while it is being processed.
	e.post(page, cardOK.fill(v))
	e.post(page, url.Values{"csrf": v["csrf"], "action": {"cancel"}})
	if err := e.db.Close(); err != nil {
		t.Fatal(err)
	}
	e.clk.add(time.Hour)
	e.start()
	if e.status("u1", id)["status"] != "processing" {
		t.Fatal(e.status("u1", id))
	}
	if expired, finished := e.job(); expired != 0 || finished != 1 {
		t.Fatal(expired, finished)
	}
	e.paidOnce("u1", id)
	if _, finished := e.job(); finished != 0 {
		t.Fatal("finished twice")
	}
}

func TestProcessing_DeclinedSlowChargeCanBeTriedAgain(t *testing.T) {
	e := newEnv(t, "u1")
	id, page := e.buy("u1", reqA, "credit_300")
	if _, err := e.db.Write.ExecContext(t.Context(), "UPDATE virtual_cards SET balance = 0 WHERE behaviour = 'slow'"); err != nil {
		t.Fatal(err)
	}
	e.payWith(page, cardSlow)
	e.clk.add(payment.SlowDelay)
	if _, finished := e.job(); finished != 1 {
		t.Fatal(finished)
	}
	p := e.status("u1", id)
	if p["status"] != "pending" || p["lastFailureCode"] != "insufficient_funds" {
		t.Fatal(p)
	}
	_, body := e.get(page, "vi")
	has(t, body, "Thẻ không đủ tiền.", "Còn 10 lần thử")
	e.payWith(page, cardOK)
	e.paidOnce("u1", id)
}

func TestWrongTries_TheEleventhCancels(t *testing.T) {
	e := newEnv(t, "u1")
	id, page := e.buy("u1", reqA, "credit_300")
	// Every kind of wrong try counts: unreadable card, another network, a decline, a wrong code.
	wrong := []card{{"9999000000000103", "TEST SUCCESS", "12/40", "999"}, {"4111111111111111", "A", "12/40", "123"}, cardDeclined}
	for i := range 3 {
		e.payWith(page, wrong[i])
	}
	e.payWith(page, cardOTP)
	for i := range 7 {
		body := e.code(page, "000000")
		has(t, body, "The code is wrong.", `name="code"`)
		if got := e.count("SELECT failures FROM payments"); got != int64(4+i) {
			t.Fatal(got)
		}
	}
	// An empty code is not a try.
	has(t, e.code(page, ""), "Enter the code.", "Tries left: 1<")
	if e.status("u1", id)["status"] != "pending" {
		t.Fatal(e.status("u1", id))
	}
	body := e.code(page, "000000")
	has(t, body, "Payment canceled", "Too many wrong tries.")
	p := e.status("u1", id)
	if p["status"] != "canceled" || p["lastFailureCode"] != "otp_failed" || e.balance("u1") != 20 {
		t.Fatal(p)
	}
}

func TestPage_CancelAndOtherCard(t *testing.T) {
	e := newEnv(t, "u1")
	id, page := e.buy("u1", reqA, "credit_300")
	e.payWith(page, cardOTP)
	has(t, e.send(page, url.Values{"action": {"other"}}), `name="number"`)
	// A code without a card waiting does nothing.
	e.code(page, "246810")
	has(t, e.send(page, url.Values{"action": {"cancel"}}), "Payment canceled", "close this page")
	p := e.status("u1", id)
	if p["status"] != "canceled" || e.count("SELECT COUNT(*) FROM payment_transactions") != 0 {
		t.Fatal(p)
	}
}

func TestPage_NotATestCardGoesNowhere(t *testing.T) {
	e := newEnv(t, "u1")
	_, page := e.buy("u1", reqA, "credit_300")
	other := card{"4111 1111 1111 1111", "REALHOLDERNAME", "11/33", "737"}
	body := e.payWith(page, other)
	has(t, body, "Only test cards starting with 9999 are accepted.")
	for _, secret := range []string{"4111 1111", "4111111111111111", "REALHOLDERNAME", "11/33", `"737"`} {
		if strings.Contains(body, secret) || strings.Contains(e.logs.text(), secret) {
			t.Fatal("echoed or logged", secret)
		}
	}
	if err := e.db.Close(); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(e.path + "*")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"4111111111111111", "4111 1111 1111 1111", "REALHOLDERNAME"} {
			if bytes.Contains(raw, []byte(secret)) {
				t.Fatal("stored", secret)
			}
		}
	}
}

func TestPage_LogsHoldNoCardCodeOrLink(t *testing.T) {
	e := newEnv(t, "u1")
	_, page := e.buy("u1", reqA, "credit_300")
	token := strings.TrimPrefix(page, "/pay/")
	e.payWith(page, card{"9999000000000509", "TEST OTP", "12/40", "567"})
	e.code(page, "135791") // wrong
	e.code(page, "246810")
	_, other := e.buy("u1", reqB, "credit_100")
	e.payWith(other, cardSlow)
	e.clk.add(payment.SlowDelay)
	e.job()
	e.get("/pay/"+token+"x", "en") // unknown link
	e.get("//pay/"+token, "en")    // the router redirects an unclean path
	e.get("/pay/"+token+"/more", "en")
	logs := e.logs.text()
	has(t, logs, `"path":"/pay/***"`)
	for _, secret := range []string{token, strings.TrimPrefix(other, "/pay/"), "9999000000000509", "9999000000000608", "246810", "135791", `"567"`, `"678"`, "TEST OTP"} {
		if strings.Contains(logs, secret) {
			t.Fatal("logged", secret)
		}
	}
	if n := e.count("SELECT COUNT(*) FROM events WHERE properties LIKE '%9999%' OR properties LIKE '%246810%'"); n != 0 {
		t.Fatal("in events")
	}
}

func TestPage_UnknownLinkAndForgedFormsChangeNothing(t *testing.T) {
	e := newEnv(t, "u1", "u2")
	_, page := e.buy("u1", reqA, "credit_300")
	v := e.form(page)
	for _, path := range []string{"/pay/nope", "/pay/" + strings.Repeat("A", 43)} {
		if code, body := e.get(path, "en"); code != 404 || !strings.Contains(body, "not valid") || strings.Contains(body, "<form") {
			t.Fatal(code, body)
		}
		if w := e.post(path, cardOK.fill(v)); w.Code != 404 {
			t.Fatal(w.Code)
		}
	}
	noCSRF := url.Values{"v": {"0"}}
	_, otherPage := e.buy("u2", reqB, "credit_300")
	for name, w := range map[string]*httptest.ResponseRecorder{
		"no token":         e.post(page, cardOK.fill(noCSRF)),
		"token of another": e.post(page, cardOK.fill(e.form(otherPage))),
		"cross site":       e.post(page, cardOK.fill(v), "Sec-Fetch-Site", "cross-site"),
		"same site":        e.post(page, cardOK.fill(v), "Sec-Fetch-Site", "same-site"),
		"other origin":     e.post(page, cardOK.fill(v), "Origin", "https://evil.example"),
		"bad body":         e.post(page, cardOK.fill(v), "Content-Type", "multipart/form-data"),
	} {
		if w.Code != 403 {
			t.Error(name, w.Code)
		}
	}
	// No version, or an unknown action: nothing happens.
	e.post(page, cardOK.fill(url.Values{"csrf": v["csrf"]}))
	e.post(page, url.Values{"csrf": v["csrf"], "action": {"refund"}})
	if e.count("SELECT COUNT(*) FROM virtual_card_entries WHERE kind = 'charge'") != 0 || e.count("SELECT SUM(failures) FROM payments") != 0 {
		t.Fatal("changed")
	}
	// The real form, from a browser that sends its origin.
	if w := e.post(page, cardOK.fill(v), "Origin", baseURL); w.Code != 303 {
		t.Fatal(w.Code)
	}
}

func TestPage_HeadersLanguagesAndNothingAboutTheApp(t *testing.T) {
	e := newEnv(t, "u1")
	_, page := e.buy("u1", reqA, "credit_1000")
	r := httptest.NewRequest(http.MethodGet, page, nil)
	r.Header.Set("Accept-Language", "vi-VN,vi;q=0.9,en;q=0.8")
	w := httptest.NewRecorder()
	e.handler.ServeHTTP(w, r)
	h := w.Header()
	for k, v := range map[string]string{
		"Cache-Control": "no-store", "Referrer-Policy": "no-referrer", "X-Frame-Options": "DENY",
		"X-Content-Type-Options": "nosniff", "X-Robots-Tag": "noindex, nofollow", "Content-Type": "text/html; charset=utf-8",
	} {
		if h.Get(k) != v {
			t.Fatal(k, h.Get(k))
		}
	}
	// The one inline stylesheet is the one the policy allows.
	_, rest, _ := strings.Cut(w.Body.String(), "<style>")
	css, _, _ := strings.Cut(rest, "</style>")
	sum := sha256.Sum256([]byte(css))
	wantCSP := "default-src 'none'; style-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
	if len(css) < 100 || h.Get("Content-Security-Policy") != wantCSP {
		t.Fatal(h.Get("Content-Security-Policy"), wantCSP)
	}
	has(t, w.Body.String(), `lang="vi"`, "Mô phỏng, không nhập thẻ thật.", "70.000đ", "1000 credit", `pattern="9999`)
	for lang, want := range map[string]string{"": "en", "fr-FR,fr;q=0.9": "en", "fr, vi;q=0.5": "vi", "en-US,vi": "en"} {
		_, body := e.get(page, lang)
		has(t, body, `lang="`+want+`"`)
	}
	// Every state of the page: no scheme, link or name of the app, no script.
	pages := []string{w.Body.String(), e.payWith(page, cardOTP), e.send(page, url.Values{"action": {"other"}}), e.payWith(page, cardSlow)}
	e.clk.add(payment.SlowDelay)
	e.job()
	_, done := e.get(page, "en")
	_, missing := e.get("/pay/nope", "vi")
	for _, body := range append(pages, done, missing) {
		lower := strings.ToLower(body)
		for _, bad := range []string{"://", "pokepoke", "poke poke", "intent:", "<script", "href=\"//", "cc-number"} {
			if strings.Contains(lower, bad) {
				t.Fatal(bad, body)
			}
		}
		if links := regexp.MustCompile(`href="[^"]*"`).FindAllString(body, -1); slices.ContainsFunc(links, func(l string) bool { return l != `href="?"` && !cardLink.MatchString(l) }) {
			t.Fatal(links)
		}
	}
}

func TestPage_RateLimitsForms(t *testing.T) {
	e := newEnv(t, "u1")
	_, page := e.buy("u1", reqA, "credit_300")
	v := url.Values{}
	var last *httptest.ResponseRecorder
	for range payment.PagePostsPerMinute + 1 {
		last = e.post(page, v)
	}
	body, _ := io.ReadAll(last.Body)
	if last.Code != 429 || last.Header().Get("Retry-After") == "" || !strings.Contains(string(body), "Too many tries") {
		t.Fatal(last.Code, string(body))
	}
}

func TestDeletedUser(t *testing.T) {
	e := newEnv(t, "u1", "u2")
	id, page := e.buy("u1", reqA, "credit_300")
	e.payWith(page, cardDeclined)
	e.payWith(page, cardSlow)
	_, other := e.buy("u2", reqA, "credit_300")
	v := e.form(other)
	if _, err := e.db.Write.ExecContext(t.Context(), "DELETE FROM users"); err != nil {
		t.Fatal(err)
	}
	e.clk.add(payment.SlowDelay)
	if _, finished := e.job(); finished != 0 {
		t.Fatal(finished)
	}
	for _, p := range []string{page, other} {
		if code, _ := e.get(p, "en"); code != 404 {
			t.Fatal(code)
		}
	}
	if w := e.post(other, cardOK.fill(v)); w.Code != 404 {
		t.Fatal(w.Code)
	}
	if w, _ := e.api("u1", "POST", "/v1/payments/orders", `{"requestId":"`+reqB+`","productId":"credit_100"}`); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w, _ := e.api("u1", "GET", "/v1/payments/orders/"+id, ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
	// The history stays, without the user; nothing was charged.
	if e.count("SELECT COUNT(*) FROM payment_transactions WHERE user_id IS NULL") != 1 ||
		e.count("SELECT COUNT(*) FROM virtual_card_entries WHERE kind = 'charge' AND status = 'succeeded'") != 0 {
		t.Fatal("history")
	}
}

func TestJob_RunsAndStops(t *testing.T) {
	e := newEnv(t, "u1")
	id, _ := e.buy("u1", reqA, "credit_300")
	e.clk.add(payment.PaymentTTL)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	job := &payment.PendingJob{Service: e.svc, Interval: time.Millisecond, Log: slog.New(slog.DiscardHandler)}
	go func() { defer close(done); job.Run(ctx) }()
	for i := 0; e.count("SELECT COUNT(*) FROM payments WHERE status = 'expired' AND id = ?", id) == 0; i++ {
		if i > 2000 {
			t.Fatal("not expired")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
}
