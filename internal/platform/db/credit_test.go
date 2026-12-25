package db

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func TestCredit_AccountEntriesAndTransaction(t *testing.T) {
	d, err := Open(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err := d.CreateUser(ctx, NewUser{ID: "u1", Email: "a@x.io", DisplayName: "A", CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := d.CreditAccount(ctx, "u1"); err != nil || ok {
		t.Fatal("account before any write", ok, err)
	}

	first := CreditEntry{Amount: 20, BalanceAfter: 20, Reason: "welcome", IdempotencyKey: "welcome", CreatedAt: 5}
	err = d.InTx(ctx, func(tx *sql.Tx) error {
		if ok, err := UserExistsTx(ctx, tx, "u1"); err != nil || !ok {
			t.Error("u1", ok, err)
		}
		if ok, err := UserExistsTx(ctx, tx, "nobody"); err != nil || ok {
			t.Error("nobody", ok, err)
		}
		for i, want := range []bool{true, false} {
			if got, err := InsertCreditAccountTx(ctx, tx, "u1", CreditAccount{Balance: 20, UpdatedAt: 5}); err != nil || got != want {
				t.Error("account", i, got, err)
			}
		}
		if first.ID, err = InsertCreditEntryTx(ctx, tx, "u1", first); err != nil {
			return err
		}
		if got, ok, err := CreditEntryByKeyTx(ctx, tx, "u1", "welcome"); err != nil || !ok || got != first {
			t.Error("by key", got, ok, err)
		}
		if _, ok, err := CreditEntryByKeyTx(ctx, tx, "u1", "other"); err != nil || ok {
			t.Error("unknown key", ok, err)
		}
		if b, err := AddCreditBalanceTx(ctx, tx, "u1", -5, 6); err != nil || b != 15 {
			t.Error("add", b, err)
		}
		if a, ok, err := CreditAccountTx(ctx, tx, "u1"); err != nil || !ok || a != (CreditAccount{Balance: 15, UpdatedAt: 6}) {
			t.Error("in tx", a, ok, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// The database itself refuses a negative balance, a second use of a key and a zero amount.
	for name, fn := range map[string]func(tx *sql.Tx) error{
		"below zero": func(tx *sql.Tx) error { _, err := AddCreditBalanceTx(ctx, tx, "u1", -16, 7); return err },
		"same key":   func(tx *sql.Tx) error { _, err := InsertCreditEntryTx(ctx, tx, "u1", first); return err },
		"zero": func(tx *sql.Tx) error {
			_, err := InsertCreditEntryTx(ctx, tx, "u1", CreditEntry{Reason: "r", IdempotencyKey: "z"})
			return err
		},
	} {
		if err := d.InTx(ctx, fn); err == nil {
			t.Error(name, "was accepted")
		}
	}

	rows, err := d.CreditEntries(ctx, "u1", 0, 10)
	if err != nil || len(rows) != 1 || rows[0] != first {
		t.Fatalf("entries: %+v %v", rows, err)
	}
	if rows, err = d.CreditEntries(ctx, "u1", first.ID, 10); err != nil || len(rows) != 0 {
		t.Fatalf("older than the first: %+v %v", rows, err)
	}

	boom := errors.New("boom")
	if err := d.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := AddCreditBalanceTx(ctx, tx, "u1", 100, 8); err != nil {
			return err
		}
		return boom
	}); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if a, _, _ := d.CreditAccount(ctx, "u1"); a.Balance != 15 {
		t.Fatalf("balance after rollback %d", a.Balance)
	}
}
