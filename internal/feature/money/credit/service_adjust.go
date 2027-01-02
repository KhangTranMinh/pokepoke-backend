package credit

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
)

// Adjust is an operator's change from /admin. nonce identifies the submitted
// form, so sending it twice writes once.
func (s *Service) Adjust(ctx context.Context, userID string, amount int64, note, nonce, actor, requestID string) (Result, error) {
	if nonce == "" {
		return Result{}, ErrInvalidChange
	}
	var res Result
	err := s.store.InTx(ctx, func(tx *sql.Tx) (err error) {
		res, err = s.Apply(ctx, tx, Change{UserID: userID, Amount: amount, Reason: ReasonAdminAdjust, Key: adminKey + nonce, Note: note, Actor: actor})
		return err
	})
	if err != nil {
		return Result{}, fmt.Errorf("adjust credit: %w", err)
	}
	if !res.Duplicate {
		// The user id only: never the email, nor the free-text note.
		s.log.LogAttrs(ctx, slog.LevelInfo, "credit adjusted",
			slog.String("requestId", requestID), slog.String("actor", actor), slog.String("userId", userID),
			slog.Int64("amount", res.Entry.Amount), slog.Int64("balance", res.Entry.BalanceAfter))
	}
	return res, nil
}
