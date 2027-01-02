// Package credit is the credit ledger (docs/api.md §14, docs/design.md §13.3):
// balances change only through Apply, which records every change once.
package credit

// Hai luật giữ sổ đúng:
//   - Mỗi lần đổi số dư là một dòng trong sổ, kèm "mã chống trùng" (idempotency key). Gọi lại cùng mã thì trả
//     kết quả cũ, không tính lần nữa. DB có ràng buộc duy nhất (user, mã) làm chốt chặn cuối.
//   - Apply nhận transaction của người gọi: quiz / chatbot / đổi quà / nạp tiền ghi "thao tác + credit" cùng lúc,
//     hoặc cả hai, hoặc không gì cả.

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Reasons of an entry (api.md §14.2); later phases add theirs.
const (
	ReasonWelcome     = "welcome"
	ReasonAdminAdjust = "admin_adjust"
	// ReasonQuizCorrect and ReasonQuizRetryCorrect: a quiz answered right, at
	// the first try or a later one.
	ReasonQuizCorrect      = "quiz_correct"
	ReasonQuizRetryCorrect = "quiz_retry_correct"
	// ReasonChatbotQuestion: a question the chatbot answered.
	ReasonChatbotQuestion = "chatbot_question"
	// ReasonRewardRedeem: rewards redeemed at checkout.
	ReasonRewardRedeem = "reward_redeem"
	// ReasonTopup: credit bought with a (simulated) payment.
	ReasonTopup = "topup"
	// ReasonRefund: the credit of a top up taken back, its money returned.
	ReasonRefund = "refund"
)

// Idempotency keys of phase 0 (design.md §13.3).
const (
	welcomeKey = "welcome"
	adminKey   = "admin:" // + nonce of the form
)

var (
	// ErrUnknownUser means there is no such account (deleted since its token was issued).
	ErrUnknownUser = errors.New("credit: unknown user")
	// ErrInvalidChange means the Change is incomplete: a programming error.
	ErrInvalidChange = errors.New("credit: change needs a non-zero amount, a reason and a key")
)

// Store is the persistence the service needs (implemented by *db.DB).
type Store interface {
	InTx(ctx context.Context, fn func(tx *sql.Tx) error) error
	CreditAccount(ctx context.Context, userID string) (db.CreditAccount, bool, error)
	CreditEntries(ctx context.Context, userID string, beforeID int64, limit int) ([]db.CreditEntry, error)
}

// Service implements the ledger.
type Service struct {
	store   Store
	welcome int64 // CREDIT_WELCOME
	clk     clock.Clock
	log     *slog.Logger
}

// NewService builds the service; welcome is the gift of a new account.
func NewService(store Store, welcome int64, clk clock.Clock, log *slog.Logger) *Service {
	return &Service{store: store, welcome: welcome, clk: clk, log: log}
}

// Welcome is the gift an account gets at its first use.
func (s *Service) Welcome() int64 { return s.welcome }
