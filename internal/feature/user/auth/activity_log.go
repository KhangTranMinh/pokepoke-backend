package auth

import (
	"context"
	"database/sql"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// ActivityLog records the account events of api.md §15.4 in the transaction of
// the change they describe (implemented by *events.Service). Which app
// installation and usage session asked is in ctx (httpx.WithClient). It must use
// only tx: see db.InTx.
//
// Khai báo ở đây (không import package events) vì events cần auth cho Bearer: import ngược lại sẽ thành vòng.
type ActivityLog interface {
	UserRegistered(ctx context.Context, tx *sql.Tx, userID string) error
	LoggedIn(ctx context.Context, tx *sql.Tx, userID string) error
}

// EnableActivityLog records registrations and sign-ins in l.
func (s *Service) EnableActivityLog(l ActivityLog) { s.activity = l }

// inSameTx turns an ActivityLog method into what the store runs in its
// transaction; nothing when there is no log.
func (s *Service) inSameTx(ctx context.Context, userID string, record func(ActivityLog, context.Context, *sql.Tx, string) error) []db.TxFunc {
	if s.activity == nil {
		return nil
	}
	return []db.TxFunc{func(tx *sql.Tx) error { return record(s.activity, ctx, tx, userID) }}
}
