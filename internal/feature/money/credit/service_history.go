package credit

// Đọc số dư và lịch sử.

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Balance returns the account of userID, creating it on the first use.
func (s *Service) Balance(ctx context.Context, userID string) (db.CreditAccount, error) {
	// Most calls find the account: no write transaction for those.
	a, ok, err := s.store.CreditAccount(ctx, userID)
	if err != nil || ok {
		return a, err
	}
	err = s.store.InTx(ctx, func(tx *sql.Tx) error {
		a, err = s.EnsureAccount(ctx, tx, userID)
		return err
	})
	if err != nil {
		return db.CreditAccount{}, fmt.Errorf("open credit account: %w", err)
	}
	return a, nil
}

// Entries returns one page of the history of userID, newest first, and the id
// to continue from (0 = no more). It opens the account on the first use.
func (s *Service) Entries(ctx context.Context, userID string, beforeID int64, limit int) ([]db.CreditEntry, int64, error) {
	if _, err := s.Balance(ctx, userID); err != nil {
		return nil, 0, err
	}
	return s.History(ctx, userID, beforeID, limit)
}

// History is Entries without opening an account: for /admin, where looking must
// not change anything.
func (s *Service) History(ctx context.Context, userID string, beforeID int64, limit int) ([]db.CreditEntry, int64, error) {
	rows, err := s.store.CreditEntries(ctx, userID, beforeID, limit+1) // one more tells whether there is a next page
	if err != nil {
		return nil, 0, fmt.Errorf("credit history: %w", err)
	}
	if len(rows) <= limit {
		return rows, 0, nil
	}
	return rows[:limit], rows[limit-1].ID, nil
}

// Account reads the account without opening one; false when there is none yet.
func (s *Service) Account(ctx context.Context, userID string) (db.CreditAccount, bool, error) {
	return s.store.CreditAccount(ctx, userID)
}
