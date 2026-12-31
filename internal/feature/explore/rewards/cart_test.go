package rewards

import (
	"errors"
	"fmt"
	"testing"
	"time"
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
