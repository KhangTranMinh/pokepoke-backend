package rewards

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
)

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
