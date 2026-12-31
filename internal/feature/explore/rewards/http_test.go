package rewards

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
)

// onlyFlag is a flags.Checker with exactly one flag on.
type onlyFlag string

func (f onlyFlag) Enabled(_ context.Context, key string, _ flags.Subject) bool {
	return key == string(f)
}

type allFlags struct{}

func (allFlags) Enabled(context.Context, string, flags.Subject) bool { return true }

func (e *testEnv) call(checker flags.Checker, method, path, user, body string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	NewHandler(e.svc, tokenIsUser{}, checker, slog.New(slog.DiscardHandler)).Register(mux)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if user != "" {
		req.Header.Set("Authorization", "Bearer "+user)
	}
	req.Header.Set("X-Installation-Id", "11111111-1111-4111-8111-111111111111")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// The field names are the contract of api.md §18.
func TestHandler_CartCheckoutCollectionJSON(t *testing.T) {
	e := newEnv(t, "u1")
	e.svc.clk = &stepClock{ms: time.Date(2027, 1, 10, 7, 59, 59, 0, time.UTC).UnixMilli() - 2000}
	id := e.add(t, "s-1", 15, 2, true)
	r, err := e.svc.Reward(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	e.svc.clk = &stepClock{ms: time.Date(2027, 1, 10, 7, 59, 59, 0, time.UTC).UnixMilli()}
	reward := func(stock int, owned, inCart bool) string {
		return fmt.Sprintf(`{"id":1,"name":"Card s-1","rarity":"rare","imageUrl":"https://x.test/images/cards/%s","price":15,"finalPrice":15,"stock":%d,"available":true,"owned":%t,"inCart":%t}`,
			r.ImageFile, stock, owned, inCart)
	}
	check := func(method, path, body, want string) {
		t.Helper()
		rec := e.call(allFlags{}, method, path, "u1", body)
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != 200 || got != want || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s: %d\n%s\nwant\n%s", method, path, rec.Code, got, want)
		}
	}
	empty := `{"items":[],"totalPrice":0,"totalFinalPrice":0,"discountPercent":0,"creditBalance":20}`
	check("GET", "/v1/me/cart", "", empty)
	full := `{"items":[{"reward":` + reward(2, false, true) + `,"addedAt":"2027-01-10T08:00:00Z"}],"totalPrice":15,"totalFinalPrice":15,"discountPercent":0,"creditBalance":20}`
	check("PUT", "/v1/me/cart/items/1", "", full)
	check("GET", "/v1/me/cart", "", full)
	check("DELETE", "/v1/me/cart/items/1", "", empty)
	check("GET", "/v1/me/rewards", "", `{"items":[]}`)
	body := `{"checkoutId":"` + strings.ToUpper(press) + `","items":[{"rewardId":1,"finalPrice":15}]}`
	done := `{"orderId":1,"items":[{"rewardId":1,"finalPrice":15}],"totalFinalPrice":15,"creditBalance":5}`
	check("POST", "/v1/me/checkout", body, done)
	check("POST", "/v1/me/checkout", strings.ToLower(body[:60])+body[60:], done)
	rec := e.call(allFlags{}, "GET", "/v1/me/rewards", "u1", "")
	if got := rec.Body.String(); rec.Code != 200 || !strings.HasPrefix(got, `{"items":[{"reward":`+reward(1, true, false)+`,"redeemedAt":"2027-01-10T`) {
		t.Fatal(got)
	}
	// The events carry the client of the request.
	if e.count(t, "SELECT COUNT(*) FROM events WHERE installation_id <> '' AND user_id = 'u1'") != 2 {
		t.Fatal("events")
	}
}

func TestHandler_Errors(t *testing.T) {
	e := newEnv(t, "u1")
	sold := e.add(t, "s-1", 100, 0, true)
	dear := e.add(t, "s-2", 100, 1, true)
	owned := e.add(t, "s-3", 100, 1, true)
	e.own(t, "u1", owned)
	checkout := func(items string) string { return `{"checkoutId":"` + press + `","items":[` + items + `]}` }
	line := func(id int64, price int) string { return fmt.Sprintf(`{"rewardId":%d,"finalPrice":%d}`, id, price) }
	many := make([]string, 21)
	for i := range many {
		many[i] = line(int64(i+1), 1)
	}
	for _, tc := range []struct {
		method, path, body string
		status             int
		want               string
	}{
		{"PUT", "/v1/me/cart/items/x", "", 400, `"invalid_parameter"`},
		{"PUT", "/v1/me/cart/items/0", "", 400, `"invalid_parameter"`},
		{"DELETE", "/v1/me/cart/items/-1", "", 400, `"invalid_parameter"`},
		{"PUT", "/v1/me/cart/items/999", "", 404, `"not_found"`},
		{"PUT", fmt.Sprintf("/v1/me/cart/items/%d", owned), "", 409, `"code":"reward_owned"`},
		{"PUT", fmt.Sprintf("/v1/me/cart/items/%d", owned), "", 409, fmt.Sprintf(`"rewardIds":[%d]`, owned)},
		{"POST", "/v1/me/checkout", "{", 400, `"invalid_body"`},
		{"POST", "/v1/me/checkout", `{"checkoutId":"x","items":[]}`, 400, `"fields":["checkoutId","items"]`},
		{"POST", "/v1/me/checkout", checkout(""), 400, `"fields":["items"]`},
		{"POST", "/v1/me/checkout", checkout(strings.Join(many, ",")), 400, `"fields":["items"]`},
		{"POST", "/v1/me/checkout", checkout(line(1, 1) + "," + line(1, 1)), 400, `"fields":["items"]`},
		{"POST", "/v1/me/checkout", checkout(`{"rewardId":1}`), 400, `"fields":["items"]`},
		{"POST", "/v1/me/checkout", checkout(line(0, 1)), 400, `"fields":["items"]`},
		{"POST", "/v1/me/checkout", checkout(line(1, -1)), 400, `"fields":["items"]`},
		{"POST", "/v1/me/checkout", checkout(strings.Join(many[:20], ",")), 409, `"reward_out_of_stock"`},
		{"POST", "/v1/me/checkout", checkout(line(sold, 100)), 409, fmt.Sprintf(`"rewardIds":[%d]`, sold)},
		{"POST", "/v1/me/checkout", checkout(line(999, 1)), 409, `"code":"reward_unavailable"`},
		{"POST", "/v1/me/checkout", checkout(line(owned, 100)), 409, `"code":"reward_owned"`},
		{"POST", "/v1/me/checkout", checkout(line(dear, 1)), 409, `"code":"price_changed"`},
		{"POST", "/v1/me/checkout", checkout(line(dear, 100)), 409, `"balance":20,"required":100`},
	} {
		rec := e.call(allFlags{}, tc.method, tc.path, "u1", tc.body)
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("%s %s %s: %d %s", tc.method, tc.path, tc.body, rec.Code, rec.Body)
		}
	}
	routes := []struct{ method, path, flag string }{
		{"GET", "/v1/me/cart", flags.Rewards}, {"PUT", "/v1/me/cart/items/1", flags.Rewards},
		{"DELETE", "/v1/me/cart/items/1", flags.Rewards}, {"POST", "/v1/me/checkout", flags.Rewards},
		{"GET", "/v1/me/rewards", flags.Collection},
	}
	for _, rt := range routes {
		if rec := e.call(allFlags{}, rt.method, rt.path, "", "{}"); rec.Code != 401 {
			t.Error(rt.path, "no token", rec.Code)
		}
		other := map[string]string{flags.Rewards: flags.Collection, flags.Collection: flags.Rewards}[rt.flag]
		if rec := e.call(onlyFlag(other), rt.method, rt.path, "u1", "{}"); rec.Code != 403 || !strings.Contains(rec.Body.String(), `"feature":"`+rt.flag+`"`) {
			t.Error(rt.path, "flag off", rec.Code, rec.Body)
		}
		if rec := e.call(onlyFlag(rt.flag), rt.method, rt.path, "u1", "{}"); rec.Code == 403 || rec.Code == 401 {
			t.Error(rt.path, "flag on", rec.Code)
		}
	}
	// Deleted while the access token was still valid.
	e.svc.credits = credit.NewService(e.db, 20, clock.RealClock{}, slog.New(slog.DiscardHandler))
	if rec := e.call(allFlags{}, "GET", "/v1/me/cart", "gone", ""); rec.Code != 401 {
		t.Error(rec.Code, rec.Body)
	}
	e.exec(t, "DROP TABLE cart_items")
	if rec := e.call(allFlags{}, "GET", "/v1/me/cart", "u1", ""); rec.Code != 500 || !strings.Contains(rec.Body.String(), "internal_error") {
		t.Error(rec.Code, rec.Body)
	}
}
