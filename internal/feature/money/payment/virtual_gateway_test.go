package payment

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time { return c.t }

var testNow = time.Date(2027, 1, 20, 8, 0, 0, 0, time.UTC)

const price = 99_000

type testEnv struct {
	db   *db.DB
	gw   *VirtualGateway
	clk  *fakeClock
	logs *bytes.Buffer
}

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	d, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := d.CreateUser(t.Context(), db.NewUser{ID: "u1", Email: "ash@example.com", DisplayName: "Ash", CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	clk, logs := &fakeClock{t: testNow}, &bytes.Buffer{}
	return &testEnv{db: d, clk: clk, logs: logs, gw: NewVirtualGateway(d, clk, slog.New(slog.NewJSONHandler(logs, nil)))}
}

func (e *testEnv) charge(ctx context.Context, c Charge) (res Result, err error) {
	err = e.db.InTx(ctx, func(tx *sql.Tx) error {
		res, err = e.gw.Charge(ctx, tx, c)
		return err
	})
	return res, err
}

func (e *testEnv) mustCharge(t *testing.T, c Charge) Result {
	t.Helper()
	res, err := e.charge(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func (e *testEnv) refund(ctx context.Context, order string) (res Result, err error) {
	err = e.db.InTx(ctx, func(tx *sql.Tx) error {
		res, err = e.gw.Refund(ctx, tx, order)
		return err
	})
	return res, err
}

func order(card int64, ref string) Charge {
	return Charge{CardID: card, Amount: price, Order: ref, Key: ref + ":1", UserID: "u1", Product: "monthly"}
}

// balance checks that the balance is the sum of the lines, and that every line
// carries the running sum, then returns the balance and the number of lines.
func (e *testEnv) balance(t *testing.T, card int64) (int64, int) {
	t.Helper()
	c, ok, err := e.gw.Card(t.Context(), card)
	if err != nil || !ok {
		t.Fatalf("card %d: %v %v", card, ok, err)
	}
	lines, next, err := e.gw.History(t.Context(), card, 0, 1000)
	if err != nil || next != 0 {
		t.Fatal(next, err)
	}
	var sum int64
	for i := len(lines) - 1; i >= 0; i-- {
		sum += lines[i].Amount
		if lines[i].BalanceAfter != sum {
			t.Errorf("card %d line %d: balance after %d, running sum %d", card, lines[i].ID, lines[i].BalanceAfter, sum)
		}
		if lines[i].Status == string(StatusDeclined) && lines[i].Amount != 0 {
			t.Errorf("declined line took %d", lines[i].Amount)
		}
	}
	if sum != c.Balance {
		t.Errorf("card %d: balance %d, sum of lines %d", card, c.Balance, sum)
	}
	return c.Balance, len(lines)
}

func TestSeed_EightCardsOfTheDocs(t *testing.T) {
	e := newEnv(t)
	cards, err := e.gw.Cards(t.Context())
	if err != nil || len(cards) != 8 {
		t.Fatal(len(cards), err)
	}
	want := []struct {
		number    string
		balance   int64
		behaviour Behaviour
	}{
		{"9999000000000103", 100_000_000, BehaviourSuccess},
		{"9999000000000202", 1_000_000, BehaviourDeclined},
		{"9999000000000301", 0, BehaviourSuccess},
		{"9999000000000400", 1_000_000, BehaviourExpired},
		{"9999000000000509", 1_000_000, BehaviourOTP},
		{"9999000000000608", 1_000_000, BehaviourSlow},
		{"9999000000000707", 1_000_000, BehaviourRenewalDeclined},
		{"9999000000000806", 150_000, BehaviourSuccess},
	}
	for i, w := range want {
		c := cards[i]
		if c.ID != int64(i+1) || c.Number != w.number || c.Balance != w.balance || c.InitialBalance != w.balance || Behaviour(c.Behaviour) != w.behaviour {
			t.Errorf("card %d: %d %s %d %s", i+1, c.ID, c.Last4(), c.Balance, c.Behaviour)
		}
		if got, lines := e.balance(t, c.ID); got != w.balance || lines != 1 {
			t.Errorf("card %d: balance %d, %d lines", c.ID, got, lines)
		}
	}
}

func TestSeed_RunningItAgainKeepsBalances(t *testing.T) {
	e := newEnv(t)
	e.mustCharge(t, order(1, "payment:a"))
	raw, err := fs.ReadFile(os.DirFS("../../../platform/db/migrations"), "014_virtual_cards.sql")
	if err != nil {
		t.Fatal(err)
	}
	up, _, found := strings.Cut(string(raw), "-- +goose Down")
	if !found {
		t.Fatal("no Down marker")
	}
	for range 2 {
		if _, err := e.db.Write.ExecContext(t.Context(), up); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, lines := e.balance(t, 1); got != 100_000_000-price || lines != 2 {
		t.Errorf("balance %d, %d lines", got, lines)
	}
	cards, err := e.gw.Cards(t.Context())
	if err != nil || len(cards) != 8 {
		t.Fatal(len(cards), err)
	}
}

// The 8 outcomes of idea-payments.md.
func TestCharge_OutcomeOfEveryCard(t *testing.T) {
	declined := func(t *testing.T, e *testEnv, card int64, c Charge, failure string) {
		t.Helper()
		before, lines := e.balance(t, card)
		res := e.mustCharge(t, c)
		if res.Status != StatusDeclined || res.Failure != failure {
			t.Errorf("%s %s, want declined %s", res.Status, res.Failure, failure)
		}
		// Shown in the history, taking nothing.
		if after, n := e.balance(t, card); after != before || n != lines+1 {
			t.Errorf("balance %d -> %d, lines %d -> %d", before, after, lines, n)
		}
		h, _, err := e.gw.History(t.Context(), card, 0, 1)
		if err != nil || h[0].FailureCode != failure || h[0].Requested != price || h[0].Email != "ash@example.com" {
			t.Errorf("history: %+v %v", h, err)
		}
	}
	paid := func(t *testing.T, e *testEnv, card int64, c Charge) {
		t.Helper()
		before, _ := e.balance(t, card)
		res := e.mustCharge(t, c)
		if res.Status != StatusSucceeded || res.Duplicate || res.Amount != price || res.Card.ID != card || len(res.Card.Last4) != 4 {
			t.Errorf("%+v", res)
		}
		if after, _ := e.balance(t, card); after != before-price {
			t.Errorf("balance %d -> %d", before, after)
		}
	}
	untouched := func(t *testing.T, e *testEnv, card int64, c Charge, status Status) Result {
		t.Helper()
		before, lines := e.balance(t, card)
		res := e.mustCharge(t, c)
		if after, n := e.balance(t, card); res.Status != status || after != before || n != lines {
			t.Errorf("%s, balance %d -> %d, lines %d -> %d", res.Status, before, after, lines, n)
		}
		return res
	}

	t.Run("0103 succeeds", func(t *testing.T) {
		paid(t, newEnv(t), 1, order(1, "payment:a"))
	})
	t.Run("0202 always declined", func(t *testing.T) {
		declined(t, newEnv(t), 2, order(2, "payment:a"), FailureCardDeclined)
	})
	t.Run("0301 no money", func(t *testing.T) {
		declined(t, newEnv(t), 3, order(3, "payment:a"), FailureInsufficientFunds)
	})
	t.Run("0400 expired", func(t *testing.T) {
		declined(t, newEnv(t), 4, order(4, "payment:a"), FailureCardExpired)
	})
	t.Run("0509 asks for the code", func(t *testing.T) {
		e := newEnv(t)
		c := order(5, "payment:a")
		untouched(t, e, 5, c, StatusOTPRequired)
		c.OTP = "000000"
		declined(t, e, 5, c, FailureOTP)
		c.OTP, c.Key = "246810", "payment:a:2"
		paid(t, e, 5, c)
	})
	t.Run("0509 renews without a code", func(t *testing.T) {
		c := order(5, "sub:a")
		c.Renewal = true
		paid(t, newEnv(t), 5, c)
	})
	t.Run("0608 is slow", func(t *testing.T) {
		e := newEnv(t)
		c := order(6, "payment:a")
		c.SubmittedAt = testNow
		if res := untouched(t, e, 6, c, StatusProcessing); !res.ReadyAt.Equal(testNow.Add(SlowDelay)) {
			t.Error("ready at", res.ReadyAt)
		}
		e.clk.t = testNow.Add(SlowDelay - time.Millisecond)
		untouched(t, e, 6, c, StatusProcessing)
		e.clk.t = testNow.Add(SlowDelay)
		paid(t, e, 6, c)
	})
	t.Run("0608 without a submit time starts now", func(t *testing.T) {
		res := untouched(t, newEnv(t), 6, order(6, "payment:a"), StatusProcessing)
		if !res.ReadyAt.Equal(testNow.Add(SlowDelay)) {
			t.Error("ready at", res.ReadyAt)
		}
	})
	t.Run("0707 pays once, refuses renewals", func(t *testing.T) {
		e := newEnv(t)
		paid(t, e, 7, order(7, "payment:a"))
		c := order(7, "sub:a")
		c.Renewal = true
		declined(t, e, 7, c, FailureCardDeclined)
	})
	t.Run("0806 has money for one month", func(t *testing.T) {
		e := newEnv(t)
		paid(t, e, 8, order(8, "payment:a"))
		c := order(8, "sub:a")
		c.Renewal = true
		declined(t, e, 8, c, FailureInsufficientFunds)
	})
}

func TestCharge_ADateInThePastExpiresTheCard(t *testing.T) {
	e := newEnv(t)
	e.clk.t = time.Date(2040, 12, 31, 23, 0, 0, 0, time.UTC)
	if res := e.mustCharge(t, order(1, "payment:a")); res.Status != StatusSucceeded {
		t.Error("in its last month:", res.Status, res.Failure)
	}
	e.clk.t = time.Date(2041, 1, 1, 0, 0, 0, 0, time.UTC)
	if res := e.mustCharge(t, order(1, "payment:b")); res.Failure != FailureCardExpired {
		t.Error("after it:", res.Status, res.Failure)
	}
}

func TestCharge_SameKeyOrOrderTakesMoneyOnce(t *testing.T) {
	e := newEnv(t)
	c := order(1, "payment:a")
	e.mustCharge(t, c)
	other := c
	other.Key = "payment:a:2"
	otherCard := order(8, "payment:a")
	otherCard.Key = "payment:a:3"
	for _, again := range []Charge{c, other, otherCard} {
		res := e.mustCharge(t, again)
		if !res.Duplicate || res.Status != StatusSucceeded || res.Card.ID != 1 || res.Amount != price {
			t.Errorf("%+v", res)
		}
	}
	if got, lines := e.balance(t, 1); got != 100_000_000-price || lines != 2 {
		t.Errorf("balance %d, %d lines", got, lines)
	}
	if got, lines := e.balance(t, 8); got != 150_000 || lines != 1 {
		t.Errorf("other card: %d, %d lines", got, lines)
	}
}

func TestCharge_ADeclineIsReplayedForItsKey(t *testing.T) {
	e := newEnv(t)
	c := order(3, "payment:a")
	first := e.mustCharge(t, c)
	if _, err := e.gw.TopUp(t.Context(), 3, price, "n1", "admin", "r"); err != nil {
		t.Fatal(err)
	}
	again := e.mustCharge(t, c)
	if first.Status != StatusDeclined || again.Status != StatusDeclined || !again.Duplicate || again.Failure != FailureInsufficientFunds {
		t.Errorf("%+v %+v", first, again)
	}
	c.Key = "payment:a:2"
	if res := e.mustCharge(t, c); res.Status != StatusSucceeded {
		t.Error("a new key:", res.Status)
	}
	if got, _ := e.balance(t, 3); got != 0 {
		t.Error("balance", got)
	}
}

func TestCharge_RefusesAReusedKeyAndIncompleteRequests(t *testing.T) {
	e := newEnv(t)
	c := order(1, "payment:a")
	e.mustCharge(t, c)
	for name, change := range map[string]func(*Charge){
		"card": func(c *Charge) { c.CardID = 2 }, "order": func(c *Charge) { c.Order = "payment:b" }, "amount": func(c *Charge) { c.Amount++ },
	} {
		x := c
		change(&x)
		if _, err := e.charge(t.Context(), x); !errors.Is(err, ErrKeyReused) {
			t.Error(name, err)
		}
	}
	for name, change := range map[string]func(*Charge){
		"card": func(c *Charge) { c.CardID = 0 }, "order": func(c *Charge) { c.Order = "" }, "amount": func(c *Charge) { c.Amount = -1 }, "key": func(c *Charge) { c.Key = "" },
	} {
		x := order(1, "payment:c")
		change(&x)
		if _, err := e.charge(t.Context(), x); !errors.Is(err, ErrInvalidCharge) {
			t.Error(name, err)
		}
	}
	if _, err := e.charge(t.Context(), order(99, "payment:d")); !errors.Is(err, ErrUnknownCard) {
		t.Error("unknown card:", err)
	}
	if got, lines := e.balance(t, 1); got != 100_000_000-price || lines != 2 {
		t.Errorf("balance %d, %d lines", got, lines)
	}
}

func TestCharge_RolledBackWithTheCallersTransaction(t *testing.T) {
	e := newEnv(t)
	boom := errors.New("boom")
	err := e.db.InTx(t.Context(), func(tx *sql.Tx) error {
		if _, err := e.gw.Charge(t.Context(), tx, order(1, "payment:a")); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if got, lines := e.balance(t, 1); got != 100_000_000 || lines != 1 {
		t.Errorf("balance %d, %d lines", got, lines)
	}
}

// Parallel charges against a balance that covers only one.
func TestCharge_Parallel(t *testing.T) {
	for name, orderOf := range map[string]func(i int) Charge{
		"different orders": func(i int) Charge { return order(8, fmt.Sprintf("payment:%d", i)) },
		"the same charge":  func(int) Charge { return order(8, "payment:a") },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			var (
				wg            sync.WaitGroup
				mu            sync.Mutex
				taken, others int
			)
			for i := range 30 {
				wg.Go(func() {
					res, err := e.charge(t.Context(), orderOf(i))
					mu.Lock()
					defer mu.Unlock()
					switch {
					case err != nil:
						t.Error(err)
					case res.Status == StatusSucceeded && !res.Duplicate:
						taken++
					default:
						others++
					}
				})
			}
			wg.Wait()
			if got, _ := e.balance(t, 8); taken != 1 || others != 29 || got != 150_000-price {
				t.Errorf("taken %d, others %d, balance %d", taken, others, got)
			}
		})
	}
}

func TestRefund_GivesBackOnce(t *testing.T) {
	e := newEnv(t)
	if _, err := e.refund(t.Context(), "payment:a"); !errors.Is(err, ErrNothingToRefund) {
		t.Fatal(err)
	}
	e.mustCharge(t, order(2, "payment:a")) // declined: nothing to give back
	if _, err := e.refund(t.Context(), "payment:a"); !errors.Is(err, ErrNothingToRefund) {
		t.Fatal(err)
	}
	e.mustCharge(t, order(8, "payment:b"))
	for i := range 2 {
		res, err := e.refund(t.Context(), "payment:b")
		if err != nil || res.Status != StatusSucceeded || res.Amount != price || res.Card.ID != 8 || res.Duplicate != (i == 1) {
			t.Fatalf("refund %d: %+v %v", i, res, err)
		}
	}
	if got, lines := e.balance(t, 8); got != 150_000 || lines != 3 {
		t.Errorf("balance %d, %d lines", got, lines)
	}
	// A refunded order is not charged again.
	c := order(8, "payment:b")
	c.Key = "payment:b:2"
	if res := e.mustCharge(t, c); !res.Duplicate {
		t.Errorf("%+v", res)
	}
}

func TestDeletedUser_LinesStay(t *testing.T) {
	e := newEnv(t)
	e.mustCharge(t, order(8, "payment:a"))
	if _, err := e.db.Write.ExecContext(t.Context(), "DELETE FROM users WHERE id = 'u1'"); err != nil {
		t.Fatal(err)
	}
	if got, lines := e.balance(t, 8); got != 150_000-price || lines != 2 {
		t.Errorf("balance %d, %d lines", got, lines)
	}
	h, _, err := e.gw.History(t.Context(), 8, 0, 1)
	if err != nil || h[0].UserID != "" || h[0].Email != "" {
		t.Errorf("%+v %v", h, err)
	}
}

func TestVerify(t *testing.T) {
	e := newEnv(t)
	good := Details{Number: "9999 0000 0000 0103", Holder: "  test   success ", Expiry: "12/40", CVV: "123"}
	for name, change := range map[string]func(*Details){
		"as printed":           func(*Details) {},
		"dashes and long year": func(d *Details) { d.Number, d.Expiry = "9999-0000-0000-0103", "12/2040" },
	} {
		d := good
		change(&d)
		c, err := e.gw.Verify(t.Context(), d)
		if err != nil || c != (Card{ID: 1, Last4: "0103"}) {
			t.Error(name, c, err)
		}
	}
	for name, tc := range map[string]struct {
		change func(*Details)
		want   error
	}{
		"a real-looking number": {func(d *Details) { d.Number = "4111 1111 1111 1111" }, ErrNotTestCard},
		"empty number":          {func(d *Details) { d.Number = "" }, ErrNotTestCard},
		"too short":             {func(d *Details) { d.Number = "9999" }, ErrWrongCard},
		"unknown number":        {func(d *Details) { d.Number = "9999 0000 0000 9999" }, ErrWrongCard},
		"holder":                {func(d *Details) { d.Holder = "TEST DECLINED" }, ErrWrongCard},
		"month":                 {func(d *Details) { d.Expiry = "11/40" }, ErrWrongCard},
		"year":                  {func(d *Details) { d.Expiry = "12/41" }, ErrWrongCard},
		"expiry format":         {func(d *Details) { d.Expiry = "1240" }, ErrWrongCard},
		"expiry letters":        {func(d *Details) { d.Expiry = "ab/cd" }, ErrWrongCard},
		"cvv":                   {func(d *Details) { d.CVV = "124" }, ErrWrongCard},
		"no cvv":                {func(d *Details) { d.CVV = "" }, ErrWrongCard},
	} {
		d := good
		tc.change(&d)
		if _, err := e.gw.Verify(t.Context(), d); !errors.Is(err, tc.want) {
			t.Error(name, err)
		}
	}
}

func TestSecretsAreNotPrintedOrLogged(t *testing.T) {
	e := newEnv(t)
	card, _, err := e.gw.Card(t.Context(), 5)
	if err != nil {
		t.Fatal(err)
	}
	d := Details{Number: card.Number, Holder: card.Holder, Expiry: "12/40", CVV: "567"}
	c := order(5, "payment:a")
	c.OTP = "246810"
	out := &bytes.Buffer{}
	for _, v := range []any{d, &d, c, card} {
		_, _ = fmt.Fprintf(out, "%v %+v %#v\n", v, v, v)
		slog.New(slog.NewJSONHandler(out, nil)).Info("x", "value", v)
	}
	out.Write(e.logs.Bytes())
	// The time of a log line has digits of its own, which may spell a secret by chance.
	printed := regexp.MustCompile(`"time":"[^"]*",`).ReplaceAllString(out.String(), "")
	for _, secret := range []string{card.Number, "567", "246810"} {
		if strings.Contains(printed, secret) {
			t.Errorf("a secret is printed: %s", printed)
		}
	}
}

func TestTopUpAndReset_AreNewLinesAndOncePerForm(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	if _, err := e.gw.Reset(ctx, 8, "n0", "admin", "r"); !errors.Is(err, ErrNothingToReset) {
		t.Fatal(err)
	}
	for i := range 2 {
		res, err := e.gw.TopUp(ctx, 8, 50_000, "n1", "admin", "r")
		if err != nil || res.Balance != 200_000 || res.Amount != 50_000 || res.Duplicate != (i == 1) {
			t.Fatalf("top up %d: %+v %v", i, res, err)
		}
	}
	e.mustCharge(t, order(8, "payment:a"))
	for i := range 2 {
		res, err := e.gw.Reset(ctx, 8, "n2", "admin", "r")
		if err != nil || res.Balance != 150_000 || res.Amount != 49_000 || res.Duplicate != (i == 1) {
			t.Fatalf("reset %d: %+v %v", i, res, err)
		}
	}
	if got, lines := e.balance(t, 8); got != 150_000 || lines != 4 {
		t.Errorf("balance %d, %d lines", got, lines)
	}
	for name, tc := range map[string]struct {
		card, amount int64
		nonce        string
		want         error
	}{
		"zero":         {1, 0, "n3", ErrBalanceLimit},
		"too much":     {1, MaxTopUp + 1, "n3", ErrBalanceLimit},
		"unknown card": {99, 1, "n3", ErrUnknownCard},
		"no nonce":     {1, 1, "", ErrInvalidCharge},
	} {
		if _, err := e.gw.TopUp(ctx, tc.card, tc.amount, tc.nonce, "admin", "r"); !errors.Is(err, tc.want) {
			t.Error(name, err)
		}
	}
	for i := range 9 {
		if _, err := e.gw.TopUp(ctx, 1, MaxTopUp, fmt.Sprint("m", i), "admin", "r"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.gw.TopUp(ctx, 1, 1, "over", "admin", "r"); !errors.Is(err, ErrBalanceLimit) {
		t.Error("over the cap:", err)
	}
	e.balance(t, 1)
}

func TestHistory_Pages(t *testing.T) {
	e := newEnv(t)
	for i := range 4 {
		e.mustCharge(t, order(1, fmt.Sprintf("payment:%d", i)))
	}
	var seen []int64
	var before int64
	for {
		rows, next, err := e.gw.History(t.Context(), 1, before, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			seen = append(seen, r.ID)
		}
		if before = next; next == 0 {
			break
		}
	}
	if len(seen) != 5 {
		t.Error(seen)
	}
	for i := 1; i < len(seen); i++ {
		if seen[i] >= seen[i-1] {
			t.Error("not newest first:", seen)
		}
	}
}
