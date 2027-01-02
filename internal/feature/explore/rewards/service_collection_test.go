package rewards

import (
	"testing"
	"time"
)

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
