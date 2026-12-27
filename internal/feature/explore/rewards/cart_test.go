package rewards

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
)

const (
	press  = "5b7f3c0e-0d0a-4d0e-8a53-7a1d2c33b7c1"
	press2 = "5b7f3c0e-0d0a-4d0e-8a53-7a1d2c33b7c2"
)

func (e *testEnv) count(t *testing.T, query string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := e.db.Read.QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// balance opens the account of userID (20 credit) or reads it.
func (e *testEnv) balance(t *testing.T, userID string) int64 {
	t.Helper()
	a, err := e.svc.credits.Balance(t.Context(), userID)
	if err != nil {
		t.Fatal(err)
	}
	return a.Balance
}

func (e *testEnv) stock(t *testing.T, id int64) int64 {
	t.Helper()
	return e.count(t, "SELECT stock FROM rewards WHERE id = ?", id)
}

func (e *testEnv) toCart(t *testing.T, userID string, id int64) {
	t.Helper()
	if _, err := e.svc.AddToCart(t.Context(), userID, id); err != nil {
		t.Fatal(err)
	}
}

// nothingBought checks that no order, event, charge or stock change is left.
func (e *testEnv) nothingBought(t *testing.T) {
	t.Helper()
	for _, q := range []string{
		"SELECT COUNT(*) FROM reward_orders", "SELECT COUNT(*) FROM reward_order_items",
		"SELECT COUNT(*) FROM credit_entries WHERE reason = 'reward_redeem'",
		"SELECT COUNT(*) FROM events WHERE name = 'reward_redeemed'",
	} {
		if n := e.count(t, q); n != 0 {
			t.Fatal(q, n)
		}
	}
}

func TestCheckout_100UsersOneCard(t *testing.T) {
	users := make([]string, 100)
	for i := range users {
		users[i] = fmt.Sprintf("u%d", i)
	}
	e := newEnv(t, users...)
	id := e.add(t, "s-1", 10, 1, true)
	for _, u := range users {
		e.balance(t, u)
		e.toCart(t, u, id)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(users))
	for i, u := range users {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = e.svc.Checkout(context.Background(), u, press, []Line{{id, 10}})
		}()
	}
	wg.Wait()
	won := 0
	for i, err := range errs {
		var refused *RefusedError
		switch {
		case err == nil:
			won++
			if e.balance(t, users[i]) != 10 {
				t.Fatal("winner", e.balance(t, users[i]))
			}
		case errors.As(err, &refused) && refused.Reason == ReasonOutOfStock:
			if e.balance(t, users[i]) != 20 || e.count(t, "SELECT COUNT(*) FROM credit_entries WHERE user_id = ? AND reason <> 'welcome'", users[i]) != 0 {
				t.Fatal("loser was charged")
			}
		default:
			t.Fatal(err)
		}
	}
	if won != 1 || e.stock(t, id) != 0 || e.count(t, "SELECT COUNT(*) FROM reward_order_items") != 1 ||
		e.count(t, "SELECT COUNT(*) FROM credit_entries WHERE reason = 'reward_redeem'") != 1 ||
		e.count(t, "SELECT COUNT(*) FROM events WHERE name = 'reward_redeemed'") != 1 ||
		e.count(t, "SELECT COUNT(*) FROM cart_items") != 99 {
		t.Fatal(won, e.stock(t, id))
	}
}

func TestCheckout_OneSoldOutItemRefusesEverything(t *testing.T) {
	e := newEnv(t, "u1")
	a := e.add(t, "s-1", 5, 3, true)
	b := e.add(t, "s-2", 5, 0, true)
	e.toCart(t, "u1", a)
	e.toCart(t, "u1", b)
	_, err := e.svc.Checkout(t.Context(), "u1", press, []Line{{a, 5}, {b, 5}})
	var refused *RefusedError
	if !errors.As(err, &refused) || refused.Reason != ReasonOutOfStock || !slices.Equal(refused.RewardIDs, []int64{b}) {
		t.Fatal(err)
	}
	e.nothingBought(t)
	if e.balance(t, "u1") != 20 || e.stock(t, a) != 3 || e.count(t, "SELECT COUNT(*) FROM cart_items") != 2 {
		t.Fatal(e.balance(t, "u1"), e.stock(t, a))
	}
}

func TestCheckout_FirstErrorOfTheTableWithEveryRewardOfIt(t *testing.T) {
	e := newEnv(t, "u1")
	soldA, soldB := e.add(t, "s-1", 100, 0, true), e.add(t, "s-2", 100, 0, false) // also switched off
	offA, offB := e.add(t, "s-3", 100, 1, false), e.add(t, "s-4", 100, 1, false)
	owned := e.add(t, "s-5", 100, 1, true)
	changed := e.add(t, "s-6", 100, 1, true)
	dear := e.add(t, "s-7", 100, 1, true)
	e.own(t, "u1", owned)
	lines := []Line{{soldB, 1}, {offA, 1}, {owned, 1}, {changed, 99}, {dear, 100}, {soldA, 100}, {offB, 100}, {999, 1}}

	steps := []struct {
		reason string
		ids    []int64
	}{
		{ReasonOutOfStock, []int64{soldB, soldA}},
		{ReasonUnavailable, []int64{offA, offB, 999}}, // 999 never existed
		{ReasonOwned, []int64{owned}},
		{ReasonPriceChanged, []int64{changed}},
	}
	for _, step := range steps {
		_, err := e.svc.Checkout(t.Context(), "u1", press, lines)
		var refused *RefusedError
		if !errors.As(err, &refused) || refused.Reason != step.reason || !slices.Equal(refused.RewardIDs, step.ids) {
			t.Fatal(step.reason, err)
		}
		lines = slices.DeleteFunc(lines, func(l Line) bool { return slices.Contains(step.ids, l.RewardID) })
		if step.reason == ReasonPriceChanged {
			lines = []Line{{changed, 100}, {dear, 100}}
		}
	}
	_, err := e.svc.Checkout(t.Context(), "u1", press, lines)
	var poor *credit.InsufficientError
	if !errors.As(err, &poor) || poor.Balance != 20 || poor.Required != 200 {
		t.Fatal(err)
	}
	if e.count(t, "SELECT COUNT(*) FROM reward_orders") != 1 || e.stock(t, changed) != 1 || e.balance(t, "u1") != 20 { // the order of own
		t.Fatal("something was written")
	}
	// The same checkout id works once the reason is gone.
	e.exec(t, "UPDATE rewards SET price = 5 WHERE id IN (?, ?)", changed, dear)
	got, err := e.svc.Checkout(t.Context(), "u1", press, []Line{{dear, 5}, {changed, 5}})
	if err != nil || got.TotalFinalPrice != 10 || got.CreditBalance != 10 || !slices.Equal(got.Items, []Line{{changed, 5}, {dear, 5}}) {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestCheckout_PriceChangedAndDiscountRoundsDown(t *testing.T) {
	e := newEnv(t, "u1")
	a, b := e.add(t, "s-1", 3, 1, true), e.add(t, "s-2", 19, 1, true)
	e.svc.plans = discount(5)
	// 3*95/100 = 2 and 19*95/100 = 18; the list prices are a change of price.
	var refused *RefusedError
	if _, err := e.svc.Checkout(t.Context(), "u1", press, []Line{{a, 3}, {b, 19}}); !errors.As(err, &refused) ||
		refused.Reason != ReasonPriceChanged || !slices.Equal(refused.RewardIDs, []int64{a, b}) {
		t.Fatal(err)
	}
	e.nothingBought(t)
	got, err := e.svc.Checkout(t.Context(), "u1", press, []Line{{a, 2}, {b, 18}})
	if err != nil || got.TotalFinalPrice != 20 || got.CreditBalance != 0 {
		t.Fatalf("%+v %v", got, err)
	}
	if e.count(t, "SELECT amount FROM credit_entries WHERE idempotency_key = ?", fmt.Sprintf("order:%d", got.OrderID)) != -20 {
		t.Fatal("ledger")
	}
	if e.count(t, "SELECT COUNT(*) FROM events WHERE name = 'reward_redeemed' AND properties = ?", fmt.Sprintf(`{"price":18,"rewardId":%d}`, b)) != 1 {
		t.Fatal("event")
	}
}

func TestCheckout_FullDiscountCostsNothing(t *testing.T) {
	e := newEnv(t, "u1")
	id := e.add(t, "s-1", 500, 1, true)
	e.svc.plans = discount(100)
	got, err := e.svc.Checkout(t.Context(), "u1", press, []Line{{id, 0}})
	if err != nil || got.TotalFinalPrice != 0 || got.CreditBalance != 20 || e.stock(t, id) != 0 ||
		e.count(t, "SELECT COUNT(*) FROM credit_entries WHERE reason <> 'welcome'") != 0 {
		t.Fatalf("%+v %v", got, err)
	}
	if again, err := e.svc.Checkout(t.Context(), "u1", press, []Line{{id, 0}}); err != nil || again.OrderID != got.OrderID {
		t.Fatal(again, err)
	}
}

func TestCheckout_SameIDAnswersTheSameOrder(t *testing.T) {
	e := newEnv(t, "u1", "u2")
	a, b := e.add(t, "s-1", 5, 1, true), e.add(t, "s-2", 7, 2, true)

	// 20 presses of the same id at once.
	var wg sync.WaitGroup
	got := make([]Order, 20)
	errs := make([]error, 20)
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], errs[i] = e.svc.Checkout(context.Background(), "u1", press, []Line{{a, 5}})
		}()
	}
	wg.Wait()
	for i := range got {
		if errs[i] != nil || got[i].OrderID != got[0].OrderID || got[i].CreditBalance != 15 {
			t.Fatal(got[i], errs[i])
		}
	}
	if e.count(t, "SELECT COUNT(*) FROM reward_orders") != 1 || e.balance(t, "u1") != 15 || e.stock(t, a) != 0 ||
		e.count(t, "SELECT COUNT(*) FROM events WHERE name = 'reward_redeemed'") != 1 {
		t.Fatal("charged twice")
	}

	// Sold out, repriced and switched off since; other items are ignored too.
	e.exec(t, "UPDATE rewards SET price = 999, enabled = 0 WHERE id = ?", a)
	e.exec(t, "UPDATE credit_accounts SET balance = 100")
	again, err := e.svc.Checkout(t.Context(), "u1", press, []Line{{b, 7}})
	if err != nil || again.OrderID != got[0].OrderID || again.TotalFinalPrice != 5 || !slices.Equal(again.Items, []Line{{a, 5}}) ||
		again.CreditBalance != 100 || e.stock(t, b) != 2 {
		t.Fatalf("%+v %v", again, err)
	}

	// The id is per user.
	other, err := e.svc.Checkout(t.Context(), "u2", press, []Line{{b, 7}})
	if err != nil || other.OrderID == got[0].OrderID || other.CreditBalance != 13 {
		t.Fatalf("%+v %v", other, err)
	}
}

func TestCheckout_SameCardTwiceAtOnceIsOneCard(t *testing.T) {
	e := newEnv(t, "u1")
	id := e.add(t, "s-1", 5, 5, true)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, p := range []string{press, press2} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = e.svc.Checkout(context.Background(), "u1", p, []Line{{id, 5}})
		}()
	}
	wg.Wait()
	var refused *RefusedError
	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.As(err, &refused) || refused.Reason != ReasonOwned:
			t.Fatal(err)
		}
	}
	if ok != 1 || e.stock(t, id) != 4 || e.balance(t, "u1") != 15 || e.count(t, "SELECT COUNT(*) FROM reward_order_items") != 1 {
		t.Fatal(ok, e.stock(t, id), e.balance(t, "u1"))
	}
}

func TestCheckout_WhileTheOperatorTakesTheLastCard(t *testing.T) {
	e := newEnv(t, "u1")
	for i := range 20 {
		id := e.add(t, fmt.Sprintf("s-%d", i), 1, 1, true)
		var wg sync.WaitGroup
		var bought, removed error
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, bought = e.svc.Checkout(context.Background(), "u1", fmt.Sprintf("5b7f3c0e-0d0a-4d0e-8a53-%012d", i), []Line{{id, 1}})
		}()
		go func() {
			defer wg.Done()
			_, removed = e.svc.AddStock(context.Background(), id, -1)
		}()
		wg.Wait()
		if (bought == nil) == (removed == nil) || e.stock(t, id) != 0 {
			t.Fatal("exactly one gets the last card", bought, removed, e.stock(t, id))
		}
	}
}

func TestCheckout_EventFailureRollsEverythingBack(t *testing.T) {
	e := newEnv(t, "u1")
	a, b := e.add(t, "s-1", 5, 1, true), e.add(t, "s-2", 5, 1, true)
	e.toCart(t, "u1", a)
	e.toCart(t, "u1", b)
	e.balance(t, "u1")
	// The second event of the order fails, after everything else was written.
	e.exec(t, fmt.Sprintf(`CREATE TRIGGER no_events BEFORE INSERT ON events WHEN NEW.properties LIKE '%%"rewardId":%d}%%'
		BEGIN SELECT RAISE(ABORT, 'no'); END`, b))
	if _, err := e.svc.Checkout(t.Context(), "u1", press, []Line{{a, 5}, {b, 5}}); err == nil {
		t.Fatal("checked out")
	}
	e.nothingBought(t)
	if e.balance(t, "u1") != 20 || e.stock(t, a) != 1 || e.stock(t, b) != 1 || e.count(t, "SELECT COUNT(*) FROM cart_items") != 2 {
		t.Fatal("not rolled back")
	}
	e.exec(t, "DROP TRIGGER no_events")
	if _, err := e.svc.Checkout(t.Context(), "u1", press, []Line{{a, 5}, {b, 5}}); err != nil {
		t.Fatal(err)
	}
	if e.count(t, "SELECT COUNT(*) FROM cart_items") != 0 {
		t.Fatal("cart not emptied")
	}
}

func TestCheckout_DeletedUser(t *testing.T) {
	e := newEnv(t)
	id := e.add(t, "s-1", 5, 1, true)
	if _, err := e.svc.Checkout(t.Context(), "gone", press, []Line{{id, 5}}); !errors.Is(err, credit.ErrUnknownUser) {
		t.Fatal(err)
	}
	if _, err := e.svc.AddToCart(t.Context(), "gone", id); !errors.Is(err, credit.ErrUnknownUser) {
		t.Fatal(err)
	}
	if _, err := e.svc.RemoveFromCart(t.Context(), "gone", id); !errors.Is(err, credit.ErrUnknownUser) {
		t.Fatal(err)
	}
}

type stepClock struct{ ms int64 }

func (c *stepClock) Now() time.Time { c.ms += 1000; return time.UnixMilli(c.ms).UTC() }

func TestCart_RulesOfAdding(t *testing.T) {
	e := newEnv(t, "u1")
	e.svc.clk = &stepClock{}
	var ids []int64
	for i := range MaxCartItems {
		id := e.add(t, fmt.Sprintf("s-%d", i), 10, 1, true)
		ids = append(ids, id)
	}
	sold := e.add(t, "s-sold", 10, 0, true)
	off := e.add(t, "s-off", 10, 1, false)
	owned := e.add(t, "s-owned", 10, 1, true)
	e.own(t, "u1", owned)

	for name, c := range map[string]struct {
		id   int64
		want error
	}{"off": {off, ErrNotFound}, "unknown": {999, ErrNotFound}, "owned": {owned, ErrOwned}} {
		if _, err := e.svc.AddToCart(t.Context(), "u1", c.id); !errors.Is(err, c.want) {
			t.Fatal(name, err)
		}
	}
	e.toCart(t, "u1", sold) // sold out can be added
	for _, id := range ids[:MaxCartItems-1] {
		e.toCart(t, "u1", id)
	}
	if _, err := e.svc.AddToCart(t.Context(), "u1", ids[MaxCartItems-1]); !errors.Is(err, ErrCartFull) {
		t.Fatal(err)
	}
	// One already there is fine in a full cart, also after it was switched off.
	e.exec(t, "UPDATE rewards SET enabled = 0 WHERE id = ?", ids[0])
	cart, err := e.svc.AddToCart(t.Context(), "u1", ids[0])
	if err != nil || len(cart.Items) != MaxCartItems {
		t.Fatal(len(cart.Items), err)
	}
	// Last added first; adding again does not move an item.
	if cart.Items[0].Reward.ID != ids[MaxCartItems-2] || cart.Items[MaxCartItems-1].Reward.ID != sold {
		t.Fatalf("%+v", cart.Items)
	}
	// The sold out one and the switched off one are not in the totals.
	if cart.TotalPrice != 10*(MaxCartItems-2) || cart.TotalFinalPrice != cart.TotalPrice {
		t.Fatal(cart.TotalPrice)
	}
	if e.count(t, "SELECT COUNT(*) FROM events WHERE name = 'cart_added'") != MaxCartItems {
		t.Fatal("one event per item added")
	}
	for range 2 { // idempotent, unknown ids too
		if cart, err = e.svc.RemoveFromCart(t.Context(), "u1", sold); err != nil || len(cart.Items) != MaxCartItems-1 {
			t.Fatal(err)
		}
	}
	if _, err := e.svc.RemoveFromCart(t.Context(), "u1", 999); err != nil {
		t.Fatal(err)
	}
}

func TestCollection_NewestFirstWithSwitchedOffCards(t *testing.T) {
	e := newEnv(t, "u1", "u2")
	e.svc.clk = &stepClock{ms: time.Date(2027, 1, 10, 8, 0, 0, 0, time.UTC).UnixMilli()}
	a, b := e.add(t, "s-1", 5, 1, true), e.add(t, "s-2", 5, 1, true)
	for i, id := range []int64{b, a} {
		if _, err := e.svc.Checkout(t.Context(), "u1", []string{press, press2}[i], []Line{{id, 5}}); err != nil {
			t.Fatal(err)
		}
	}
	e.exec(t, "UPDATE rewards SET enabled = 0 WHERE id = ?", b)
	c, err := e.svc.Collection(t.Context(), "u1")
	if err != nil || len(c.Items) != 2 || c.Items[0].Reward.ID != a || c.Items[1].Reward.ID != b {
		t.Fatalf("%+v %v", c, err)
	}
	old := c.Items[1].Reward
	if old.Available || !old.Owned || old.InCart || old.Stock != 0 || c.Items[0].RedeemedAt <= c.Items[1].RedeemedAt {
		t.Fatalf("%+v", c.Items)
	}
	if other, err := e.svc.Collection(t.Context(), "u2"); err != nil || len(other.Items) != 0 {
		t.Fatal(other, err)
	}
}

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
	e.svc.credits = credit.NewService(e.db, 20, clock.System{}, slog.New(slog.DiscardHandler))
	if rec := e.call(allFlags{}, "GET", "/v1/me/cart", "gone", ""); rec.Code != 401 {
		t.Error(rec.Code, rec.Body)
	}
	e.exec(t, "DROP TABLE cart_items")
	if rec := e.call(allFlags{}, "GET", "/v1/me/cart", "u1", ""); rec.Code != 500 || !strings.Contains(rec.Body.String(), "internal_error") {
		t.Error(rec.Code, rec.Body)
	}
}
