package chatbot

// Một tin nhắn (docs/api.md §17.2): tính câu trả lời TRƯỚC, rồi trong một transaction: xem đã trả lời tin này
// chưa -> trừ credit -> lưu câu trả lời -> ghi sự kiện. Nhờ pool ghi chỉ có một kết nối, hai request cùng
// messageId chạy lần lượt: request sau thấy câu đã lưu và không bị trừ nữa.
//
// Câu hỏi của user không được lưu, không vào sự kiện, không vào log. Reply.Match có chứa nó: không đụng tới.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

const (
	// ReplyTTL is how long a message sent again reads its first answer.
	ReplyTTL = 24 * time.Hour
	// MaxTextRunes is the longest question, after trimming (api.md §17.2).
	MaxTextRunes = maxTextRunes
)

// Actions a reply may offer (api.md §17.2).
const (
	ActionOpenQuiz  = "open_quiz"
	ActionOpenTopup = "open_topup"
)

// creditKey is the idempotency key of the credit of one message (design.md §13.3).
const creditKey = "chatbot:"

const insufficientText = "Bạn đã hết credit"

// Credits is the ledger (implemented by *credit.Service).
type Credits interface {
	Balance(ctx context.Context, userID string) (db.CreditAccount, error)
	EnsureAccount(ctx context.Context, tx *sql.Tx, userID string) (db.CreditAccount, error)
	Apply(ctx context.Context, tx *sql.Tx, c credit.Change) (credit.Result, error)
}

// Recorder writes server events (implemented by *events.Service).
type Recorder interface {
	Record(ctx context.Context, tx *sql.Tx, e events.Event) error
}

// ReplyStore is the persistence of the service (implemented by *db.DB).
type ReplyStore interface {
	InTx(ctx context.Context, fn func(tx *sql.Tx) error) error
	ChatbotReply(ctx context.Context, userID, messageID string, after int64) (string, bool, error)
	DeleteChatbotReplies(ctx context.Context, beforeMillis int64) (int64, error)
	ListFavourites(ctx context.Context, userID string) ([]db.FavouriteRow, error)
	ChatbotIntentCounts(ctx context.Context, daySince, weekSince int64) ([]db.ChatbotIntentCount, error)
}

// Response is the body of POST /v1/chatbot. It is also what chatbot_replies keeps:
// Bubbles stay raw so a stored answer comes back exactly as it was.
type Response struct {
	Intent        string          `json:"intent"`
	Bubbles       json.RawMessage `json:"bubbles"`
	Suggestions   []string        `json:"suggestions"`
	Actions       []string        `json:"actions"`
	Context       string          `json:"context"`
	CreditCost    int64           `json:"creditCost"`
	CreditBalance int64           `json:"creditBalance"`
}

// Intro is the body of GET /v1/chatbot/intro.
type Intro struct {
	Bubbles       []Bubble `json:"bubbles"`
	Suggestions   []string `json:"suggestions"`
	CreditCost    int64    `json:"creditCost"`
	CreditBalance int64    `json:"creditBalance"`
}

// Message is one question of a signed-in user.
type Message struct {
	UserID    string
	MessageID string // lower case UUID
	Text      string // trimmed, 1..MaxTextRunes
	Context   string
	// Actions are the actions whose feature is on for this user.
	Actions []string
}

// Service is the chatbot behind /v1/chatbot.
type Service struct {
	engine   *Engine
	store    ReplyStore
	credits  Credits
	recorder Recorder
	cost     int64 // CHATBOT_CREDIT_COST
	clk      clock.Clock
}

// NewService builds the service; cost is the credit of one answered question.
func NewService(engine *Engine, store ReplyStore, credits Credits, recorder Recorder, cost int64, clk clock.Clock) *Service {
	return &Service{engine: engine, store: store, credits: credits, recorder: recorder, cost: cost, clk: clk}
}

// Intro is what a new chatbot shows, with the price and the balance of userID.
func (s *Service) Intro(ctx context.Context, userID string) (Intro, error) {
	account, err := s.credits.Balance(ctx, userID)
	if err != nil {
		return Intro{}, fmt.Errorf("chatbot intro: %w", err)
	}
	bubbles, suggestions := s.engine.Intro()
	return Intro{Bubbles: bubbles, Suggestions: suggestions, CreditCost: s.cost, CreditBalance: account.Balance}, nil
}

// Send answers m.
//
//   - A message already answered in the last 24 hours reads that answer again,
//     with the current balance; its text and context are not looked at.
//   - A question that costs more than the balance reads insufficient_credit.
//     Nothing is charged or stored, so the same message can be sent again after
//     the balance grew.
//   - Otherwise the answer, its credit and its events are written together.
//
// The client of ctx (httpx.WithClient) goes into the events.
func (s *Service) Send(ctx context.Context, m Message) (Response, error) {
	after := s.clk.Now().Add(-ReplyTTL).UnixMilli()
	// A resend needs no answer and no write.
	stored, found, err := s.store.ChatbotReply(ctx, m.UserID, m.MessageID, after)
	if err != nil {
		return Response{}, err
	}
	if found {
		account, err := s.credits.Balance(ctx, m.UserID)
		if err != nil {
			return Response{}, fmt.Errorf("chatbot balance: %w", err)
		}
		return replay(stored, account.Balance)
	}

	// Before the transaction: inside it only tx may touch the database.
	reply, err := s.engine.Answer(ctx, Query{Text: m.Text, Context: m.Context, Favourites: s.favouritesOf(m.UserID)})
	if err != nil {
		return Response{}, fmt.Errorf("chatbot answer: %w", err)
	}
	out, err := response(reply.Intent, reply.Bubbles, reply.Suggestions, reply.Actions, reply.Context)
	if err != nil {
		return Response{}, err
	}
	if reply.Chargeable {
		out.CreditCost = s.cost
	}
	err = s.store.InTx(ctx, func(tx *sql.Tx) error {
		account, err := s.credits.EnsureAccount(ctx, tx, m.UserID)
		if err != nil {
			return err
		}
		// Answered by a parallel request since the check above.
		stored, found, err := db.ChatbotReplyTx(ctx, tx, m.UserID, m.MessageID, after)
		if err != nil {
			return err
		}
		if found {
			out, err = replay(stored, account.Balance)
			return err
		}
		out.CreditBalance = account.Balance
		if out.CreditCost > account.Balance {
			if out, err = insufficient(m, account.Balance); err != nil {
				return err
			}
			return s.record(ctx, tx, m.UserID, events.ChatbotAsked, map[string]any{"intent": out.Intent})
		}
		if out.CreditCost > 0 {
			if out.CreditBalance, err = s.charge(ctx, tx, m.UserID, m.MessageID, out.CreditCost); err != nil {
				return err
			}
		}
		b, err := json.Marshal(out)
		if err != nil {
			return fmt.Errorf("encode chatbot reply: %w", err)
		}
		if err := db.SaveChatbotReplyTx(ctx, tx, m.UserID, m.MessageID, string(b), s.clk.Now().UnixMilli()); err != nil {
			return err
		}
		if err := s.record(ctx, tx, m.UserID, events.ChatbotAsked, map[string]any{"intent": out.Intent}); err != nil {
			return err
		}
		if out.CreditCost > 0 && out.CreditBalance == 0 {
			return s.record(ctx, tx, m.UserID, events.CreditDepleted, nil)
		}
		return nil
	})
	if err != nil {
		return Response{}, fmt.Errorf("chatbot message: %w", err)
	}
	return out, nil
}

// charge takes cost for one message and returns the new balance.
func (s *Service) charge(ctx context.Context, tx *sql.Tx, userID, messageID string, cost int64) (int64, error) {
	c := credit.Change{UserID: userID, Amount: -cost, Reason: credit.ReasonChatbotQuestion, Key: creditKey + messageID}
	res, err := s.credits.Apply(ctx, tx, c)
	// The key was paid but its answer has expired: a new question, paid again,
	// or an old id would get free answers for ever.
	if err == nil && res.Duplicate {
		c.Key = fmt.Sprintf("%s%s:%d", creditKey, messageID, s.clk.Now().UnixMilli())
		res, err = s.credits.Apply(ctx, tx, c)
	}
	if err != nil {
		return 0, fmt.Errorf("charge chatbot question: %w", err)
	}
	return res.Entry.BalanceAfter, nil
}

func (s *Service) record(ctx context.Context, tx *sql.Tx, userID, name string, properties map[string]any) error {
	c := httpx.ClientFrom(ctx)
	return s.recorder.Record(ctx, tx, events.Event{
		Name: name, UserID: userID, InstallationID: c.InstallationID, SessionID: c.SessionID, Properties: properties,
	})
}

func (s *Service) favouritesOf(userID string) func(context.Context) ([]int64, error) {
	return func(ctx context.Context) ([]int64, error) {
		rows, err := s.store.ListFavourites(ctx, userID)
		if err != nil {
			return nil, err
		}
		ids := make([]int64, len(rows))
		for i, r := range rows {
			ids[i] = r.ID
		}
		return ids, nil
	}
}

// CleanupExpired deletes the answers older than ReplyTTL (the daily cleanup job).
func (s *Service) CleanupExpired(ctx context.Context) (int64, error) {
	return s.store.DeleteChatbotReplies(ctx, s.clk.Now().Add(-ReplyTTL).UnixMilli())
}

func response(intent string, bubbles []Bubble, suggestions, actions []string, chatbotCtx string) (Response, error) {
	raw, err := json.Marshal(bubbles)
	if err != nil {
		return Response{}, fmt.Errorf("encode chatbot bubbles: %w", err)
	}
	return Response{Intent: intent, Bubbles: raw, Suggestions: suggestions, Actions: actions, Context: chatbotCtx}, nil
}

// insufficient is the answer to a question the user cannot pay for. The
// conversation does not move: the context sent is returned.
func insufficient(m Message, balance int64) (Response, error) {
	chatbotCtx := m.Context
	if len(chatbotCtx) > maxContextLen {
		chatbotCtx = ""
	}
	out, err := response(IntentInsufficientCredit, []Bubble{{Type: BubbleText, Text: insufficientText}},
		[]string{}, append([]string{}, m.Actions...), chatbotCtx)
	out.CreditBalance = balance
	return out, err
}

func replay(stored string, balance int64) (Response, error) {
	var out Response
	if err := json.Unmarshal([]byte(stored), &out); err != nil {
		return Response{}, fmt.Errorf("read stored chatbot reply: %w", err)
	}
	out.CreditBalance = balance
	return out, nil
}
