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
	"fmt"
	"log/slog"
	"strings"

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

// InsufficientError refuses spending more than the balance (api.md §7 insufficient_credit).
type InsufficientError struct {
	Balance  int64
	Required int64
}

func (e *InsufficientError) Error() string {
	return fmt.Sprintf("credit: insufficient credit: balance %d, required %d", e.Balance, e.Required)
}

// Change is one request to add (positive) or spend (negative) credit.
type Change struct {
	UserID string
	Amount int64
	Reason string
	Key    string // idempotency key, unique per user
	Note   string // admin adjustments only
	Actor  string // admin username
}

// Result is what Apply did. With Duplicate, Entry is the one written the first
// time the key was used.
type Result struct {
	Entry     db.CreditEntry
	Duplicate bool
}

// Store is the persistence the service needs (implemented by *db.DB).
type Store interface {
	InTx(ctx context.Context, fn func(tx *sql.Tx) error) error
	CreditAccount(ctx context.Context, userID string) (db.CreditAccount, bool, error)
	CreditEntries(ctx context.Context, userID string, beforeID int64, limit int) ([]db.CreditEntry, error)
	GetUser(ctx context.Context, id string) (db.User, bool, error)
	GetUserByEmail(ctx context.Context, email string) (db.User, bool, error)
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

// EnsureAccount returns the account of userID inside tx, creating it with the
// welcome gift when this is the first time anything touches their credit.
func (s *Service) EnsureAccount(ctx context.Context, tx *sql.Tx, userID string) (db.CreditAccount, error) {
	a, ok, err := db.CreditAccountTx(ctx, tx, userID)
	if err != nil || ok {
		return a, err
	}
	exists, err := db.UserExistsTx(ctx, tx, userID)
	if err != nil {
		return db.CreditAccount{}, err
	}
	if !exists {
		return db.CreditAccount{}, ErrUnknownUser
	}
	a = db.CreditAccount{Balance: s.welcome, UpdatedAt: s.clk.Now().UnixMilli()}
	created, err := db.InsertCreditAccountTx(ctx, tx, userID, a)
	if err != nil {
		return db.CreditAccount{}, err
	}
	if !created || s.welcome == 0 { // an entry never has amount 0
		return a, nil
	}
	if _, err := db.InsertCreditEntryTx(ctx, tx, userID, db.CreditEntry{
		Amount: s.welcome, BalanceAfter: s.welcome, Reason: ReasonWelcome, IdempotencyKey: welcomeKey, CreatedAt: a.UpdatedAt,
	}); err != nil {
		return db.CreditAccount{}, err
	}
	return a, nil
}

// Apply records c inside the caller's transaction, so the action that earns or
// costs the credit commits or rolls back with it. Inside tx only tx may touch
// the database (see db.InTx).
//
//   - A key already used by this user returns the earlier entry (Duplicate).
//   - Spending more than the balance returns *InsufficientError and writes
//     nothing, whether the caller then commits or not.
//   - The welcome gift comes first when the user has no account yet.
func (s *Service) Apply(ctx context.Context, tx *sql.Tx, c Change) (Result, error) {
	if c.Amount == 0 || c.Reason == "" || c.Key == "" || c.UserID == "" {
		return Result{}, ErrInvalidChange
	}
	old, found, err := db.CreditEntryByKeyTx(ctx, tx, c.UserID, c.Key)
	if err != nil {
		return Result{}, err
	}
	if found {
		return Result{Entry: old, Duplicate: true}, nil
	}
	// Check the balance before anything is written, the welcome gift included.
	a, ok, err := db.CreditAccountTx(ctx, tx, c.UserID)
	if err != nil {
		return Result{}, err
	}
	if !ok {
		a.Balance = s.welcome
	}
	if c.Amount < 0 && a.Balance+c.Amount < 0 {
		return Result{}, &InsufficientError{Balance: a.Balance, Required: -c.Amount}
	}
	if _, err := s.EnsureAccount(ctx, tx, c.UserID); err != nil {
		return Result{}, err
	}
	// The key may be "welcome" itself, just written by EnsureAccount.
	if c.Key == welcomeKey {
		e, _, err := db.CreditEntryByKeyTx(ctx, tx, c.UserID, c.Key)
		return Result{Entry: e, Duplicate: true}, err
	}
	e := db.CreditEntry{
		Amount: c.Amount, Reason: c.Reason, IdempotencyKey: c.Key,
		Note: c.Note, Actor: c.Actor, CreatedAt: s.clk.Now().UnixMilli(),
	}
	if e.BalanceAfter, err = db.AddCreditBalanceTx(ctx, tx, c.UserID, c.Amount, e.CreatedAt); err != nil {
		return Result{}, err
	}
	if e.ID, err = db.InsertCreditEntryTx(ctx, tx, c.UserID, e); err != nil {
		return Result{}, err
	}
	return Result{Entry: e}, nil
}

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

// UserByEmail finds an account by its exact email; false when there is none.
func (s *Service) UserByEmail(ctx context.Context, email string) (db.User, bool, error) {
	u, ok, err := s.store.GetUserByEmail(ctx, strings.ToLower(strings.TrimSpace(email)))
	if err != nil {
		return db.User{}, false, fmt.Errorf("find user by email: %w", err)
	}
	return u, ok, nil
}

// User returns an account by id; false when there is none.
func (s *Service) User(ctx context.Context, id string) (db.User, bool, error) {
	u, ok, err := s.store.GetUser(ctx, id)
	if err != nil {
		return db.User{}, false, fmt.Errorf("find user: %w", err)
	}
	return u, ok, nil
}
