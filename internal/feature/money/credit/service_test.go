package credit

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

var testNow = time.Date(2026, 12, 28, 8, 0, 0, 0, time.UTC)

type testEnv struct {
	db   *db.DB
	svc  *Service
	logs *bytes.Buffer
}

func newEnv(t *testing.T, welcome int64, users ...string) *testEnv {
	t.Helper()
	d, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, id := range users {
		// CreatedAt 1: the account existed long before credit did.
		if err := d.CreateUser(t.Context(), db.NewUser{ID: id, Email: id + "@example.com", DisplayName: id, CreatedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	logs := &bytes.Buffer{}
	return &testEnv{db: d, logs: logs, svc: NewService(d, welcome, fixedClock{testNow}, slog.New(slog.NewJSONHandler(logs, nil)))}
}

func (e *testEnv) apply(ctx context.Context, c Change) (res Result, err error) {
	err = e.db.InTx(ctx, func(tx *sql.Tx) error {
		res, err = e.svc.Apply(ctx, tx, c)
		return err
	})
	return res, err
}

func spend(user string, amount int64, key string) Change {
	return Change{UserID: user, Amount: -amount, Reason: "chatbot_question", Key: key}
}

// checkLedger verifies the balance is the sum of the entries and returns both.
func (e *testEnv) checkLedger(t *testing.T, user string) (balance int64, entries int) {
	t.Helper()
	var sum int64
	if err := e.db.Read.QueryRowContext(t.Context(), "SELECT COALESCE(SUM(amount),0), COUNT(*) FROM credit_entries WHERE user_id = ?", user).Scan(&sum, &entries); err != nil {
		t.Fatal(err)
	}
	a, ok, err := e.db.CreditAccount(t.Context(), user)
	if err != nil {
		t.Fatal(err)
	}
	if ok && a.Balance != sum {
		t.Fatalf("balance %d, sum of entries %d", a.Balance, sum)
	}
	return a.Balance, entries
}

func TestBalance_ExistingAccountGetsTheWelcomeGiftOnce(t *testing.T) {
	e := newEnv(t, 20, "u1")
	for range 2 {
		a, err := e.svc.Balance(t.Context(), "u1")
		if err != nil || a != (db.CreditAccount{Balance: 20, UpdatedAt: testNow.UnixMilli()}) {
			t.Fatalf("%+v %v", a, err)
		}
	}
	if b, n := e.checkLedger(t, "u1"); b != 20 || n != 1 {
		t.Fatalf("balance %d, %d entries", b, n)
	}
}

func TestBalance_ConcurrentFirstCallsGiveOneGift(t *testing.T) {
	e := newEnv(t, 20, "u1")
	var wg sync.WaitGroup
	for range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if a, err := e.svc.Balance(t.Context(), "u1"); err != nil || a.Balance != 20 {
				t.Errorf("%+v %v", a, err)
			}
		}()
	}
	wg.Wait()
	if b, n := e.checkLedger(t, "u1"); b != 20 || n != 1 {
		t.Fatalf("balance %d, %d entries", b, n)
	}
}

func TestApply_ParallelSpendingStopsAtZero(t *testing.T) {
	e := newEnv(t, 10, "u1")
	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		ok, short int
	)
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.apply(t.Context(), spend("u1", 1, fmt.Sprintf("chatbot:%d", i)))
			var insufficient *InsufficientError
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				ok++
			case errors.As(err, &insufficient):
				short++
			default:
				t.Errorf("apply: %v", err)
			}
		}()
	}
	wg.Wait()
	if ok != 10 || short != 40 {
		t.Fatalf("%d succeeded, %d refused", ok, short)
	}
	if b, n := e.checkLedger(t, "u1"); b != 0 || n != 11 {
		t.Fatalf("balance %d, %d entries", b, n)
	}
}

func TestApply_SameKeyReturnsTheEarlierResult(t *testing.T) {
	e := newEnv(t, 20, "u1", "u2")
	first, err := e.apply(t.Context(), spend("u1", 20, "order:1"))
	if err != nil || first.Duplicate || first.Entry.BalanceAfter != 0 {
		t.Fatalf("%+v %v", first, err)
	}
	// The balance is 0 now: a repeat is still the earlier success, not "insufficient".
	again, err := e.apply(t.Context(), spend("u1", 20, "order:1"))
	if err != nil || !again.Duplicate || again.Entry != first.Entry {
		t.Fatalf("%+v %v", again, err)
	}
	// Keys are per user.
	if other, err := e.apply(t.Context(), spend("u2", 1, "order:1")); err != nil || other.Duplicate {
		t.Fatalf("%+v %v", other, err)
	}
	if res, err := e.apply(t.Context(), Change{UserID: "u1", Amount: 5, Reason: ReasonWelcome, Key: welcomeKey}); err != nil || !res.Duplicate || res.Entry.Amount != 20 {
		t.Fatalf("welcome key: %+v %v", res, err)
	}
	if b, n := e.checkLedger(t, "u1"); b != 0 || n != 2 {
		t.Fatalf("balance %d, %d entries", b, n)
	}
}

func TestApply_InsufficientWritesNothingEvenWhenTheCallerCommits(t *testing.T) {
	e := newEnv(t, 20, "u1")
	err := e.db.InTx(t.Context(), func(tx *sql.Tx) error {
		_, err := e.svc.Apply(t.Context(), tx, spend("u1", 21, "order:1"))
		var short *InsufficientError
		if !errors.As(err, &short) || *short != (InsufficientError{Balance: 20, Required: 21}) || short.Error() == "" {
			t.Errorf("err %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := e.db.CreditAccount(t.Context(), "u1"); ok {
		t.Fatal("account created")
	}
	if _, n := e.checkLedger(t, "u1"); n != 0 {
		t.Fatalf("%d entries", n)
	}
}

func TestApply_RollsBackWithTheCaller(t *testing.T) {
	e := newEnv(t, 20, "u1")
	boom := errors.New("the action failed")
	err := e.db.InTx(t.Context(), func(tx *sql.Tx) error {
		if _, err := e.svc.Apply(t.Context(), tx, spend("u1", 5, "quiz:1")); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if _, n := e.checkLedger(t, "u1"); n != 0 {
		t.Fatalf("%d entries", n)
	}
}

func TestApply_BadChangeAndUnknownUser(t *testing.T) {
	e := newEnv(t, 20, "u1")
	for _, c := range []Change{{UserID: "u1", Reason: "r", Key: "k"}, {UserID: "u1", Amount: 1, Key: "k"}, {UserID: "u1", Amount: 1, Reason: "r"}} {
		if _, err := e.apply(t.Context(), c); !errors.Is(err, ErrInvalidChange) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	if _, err := e.apply(t.Context(), spend("nobody", 1, "k")); !errors.Is(err, ErrUnknownUser) {
		t.Errorf("unknown user: %v", err)
	}
	if _, err := e.svc.Balance(t.Context(), "nobody"); !errors.Is(err, ErrUnknownUser) {
		t.Errorf("unknown user: %v", err)
	}
	if _, err := e.svc.Adjust(t.Context(), "u1", 1, "n", "", "admin", "r"); !errors.Is(err, ErrInvalidChange) {
		t.Errorf("no nonce: %v", err)
	}
}

func TestBalance_ZeroGiftOpensAnEmptyAccount(t *testing.T) {
	e := newEnv(t, 0, "u1")
	if a, err := e.svc.Balance(t.Context(), "u1"); err != nil || a.Balance != 0 {
		t.Fatalf("%+v %v", a, err)
	}
	if _, n := e.checkLedger(t, "u1"); n != 0 {
		t.Fatalf("%d entries", n)
	}
}

func TestEntries_PagesHaveNoGapsAndNoRepeats(t *testing.T) {
	e := newEnv(t, 20, "u1", "u2")
	for i := range 12 {
		for _, u := range []string{"u1", "u2"} { // interleaved ids
			if _, err := e.apply(t.Context(), spend(u, 1, fmt.Sprintf("chatbot:%d", i))); err != nil {
				t.Fatal(err)
			}
		}
	}
	var (
		seen   []int64
		before int64
	)
	for page := 0; ; page++ {
		rows, next, err := e.svc.Entries(t.Context(), "u1", before, 5)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if len(seen) > 0 && r.ID >= seen[len(seen)-1] {
				t.Fatalf("id %d out of order", r.ID)
			}
			seen = append(seen, r.ID)
		}
		if page == 0 { // a new entry while paging does not shift the next pages
			if _, err := e.apply(t.Context(), spend("u1", 1, "chatbot:late")); err != nil {
				t.Fatal(err)
			}
		}
		if next == 0 {
			break
		}
		before = next
	}
	if len(seen) != 13 { // 12 spends + welcome
		t.Fatalf("saw %d entries", len(seen))
	}
}

func TestDeletingAUserRemovesTheirCredit(t *testing.T) {
	e := newEnv(t, 20, "u1")
	if _, err := e.svc.Balance(t.Context(), "u1"); err != nil {
		t.Fatal(err)
	}
	if ok, err := e.db.DeleteUser(t.Context(), "u1"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	var n int
	if err := e.db.Read.QueryRowContext(t.Context(), "SELECT (SELECT COUNT(*) FROM credit_accounts) + (SELECT COUNT(*) FROM credit_entries)").Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d rows left, %v", n, err)
	}
}

func TestAdjust_SameFormWritesOnceAndLogsNoEmailOrNote(t *testing.T) {
	e := newEnv(t, 20, "u1")
	u, ok, err := e.svc.UserByEmail(t.Context(), " U1@Example.com ")
	if err != nil || !ok || u.ID != "u1" {
		t.Fatal(u, ok, err)
	}
	if u, ok, err = e.svc.User(t.Context(), "u1"); err != nil || !ok || u.Email == "" {
		t.Fatal(u, ok, err)
	}
	for i := range 2 {
		res, err := e.svc.Adjust(t.Context(), "u1", 50, "refund for secret@example.com", "n1", "admin", "r")
		if err != nil || res.Duplicate != (i == 1) || res.Entry.BalanceAfter != 70 || res.Entry.Reason != ReasonAdminAdjust {
			t.Fatalf("%d: %+v %v", i, res, err)
		}
	}
	if b, n := e.checkLedger(t, "u1"); b != 70 || n != 2 {
		t.Fatalf("balance %d, %d entries", b, n)
	}
	logs := e.logs.String()
	if bytes.Count(e.logs.Bytes(), []byte("credit adjusted")) != 1 || bytes.Contains(e.logs.Bytes(), []byte("@")) {
		t.Fatalf("logs: %s", logs)
	}
}

func TestService_DatabaseErrorsAreReturned(t *testing.T) {
	e := newEnv(t, 20, "u1")
	_ = e.db.Close()
	ctx := t.Context()
	if _, err := e.svc.Balance(ctx, "u1"); err == nil {
		t.Error("balance")
	}
	if _, _, err := e.svc.Entries(ctx, "u1", 0, 5); err == nil {
		t.Error("entries")
	}
	if _, _, err := e.svc.History(ctx, "u1", 0, 5); err == nil {
		t.Error("history")
	}
	if _, err := e.svc.Adjust(ctx, "u1", 1, "n", "n1", "admin", "r"); err == nil {
		t.Error("adjust")
	}
	if _, _, err := e.svc.UserByEmail(ctx, "x@y.z"); err == nil {
		t.Error("by email")
	}
	if _, _, err := e.svc.User(ctx, "u1"); err == nil {
		t.Error("user")
	}
}
