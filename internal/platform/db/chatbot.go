package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// ChatbotSignature is compared to decide whether the chatbot index must be rebuilt
// (see the ChatbotSignature query).
type ChatbotSignature struct {
	Details, NewestDetail, NewestCatalog, Images, ImageIDs int64
}

// ChatbotPokemon is one visible catalog row with its stored detail payload
// ("" when the detail is not cached yet).
type ChatbotPokemon struct {
	ListedPokemon
	Payload string
}

// ChatbotSignature reads the current signature of the chatbot index sources.
func (d *DB) ChatbotSignature(ctx context.Context) (ChatbotSignature, error) {
	r, err := d.ReadQ.ChatbotSignature(ctx)
	if err != nil {
		return ChatbotSignature{}, fmt.Errorf("chatbot signature: %w", err)
	}
	return ChatbotSignature{Details: r.Details, NewestDetail: r.NewestDetail, NewestCatalog: r.NewestCatalog, Images: r.Images, ImageIDs: r.ImageIds}, nil
}

// ChatbotCatalog returns the visible catalog in PokeAPI order with details.
func (d *DB) ChatbotCatalog(ctx context.Context) ([]ChatbotPokemon, error) {
	rows, err := d.ReadQ.ListChatbotPokemon(ctx)
	if err != nil {
		return nil, fmt.Errorf("chatbot catalog: %w", err)
	}
	out := make([]ChatbotPokemon, len(rows))
	for i, r := range rows {
		out[i] = ChatbotPokemon{
			ListedPokemon: ListedPokemon{ID: r.ID, Name: r.Name, Types: r.Types, ImageStatus: r.ImageStatus},
			Payload:       r.Payload,
		}
	}
	return out, nil
}

// ChatbotIntentCount is how often one intent was answered lately.
type ChatbotIntentCount struct {
	Intent    string
	Day, Week int64
}

func chatbotReply(ctx context.Context, q *sqlc.Queries, userID, messageID string, after int64) (string, bool, error) {
	s, err := q.GetChatbotReply(ctx, sqlc.GetChatbotReplyParams{UserID: userID, MessageID: messageID, After: after})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", false, nil
	case err != nil:
		return "", false, fmt.Errorf("get chatbot reply: %w", err)
	}
	return s, true, nil
}

// ChatbotReply returns the answer stored for a message of userID after the given
// time; false when there is none.
func (d *DB) ChatbotReply(ctx context.Context, userID, messageID string, after int64) (string, bool, error) {
	return chatbotReply(ctx, d.ReadQ, userID, messageID, after)
}

// ChatbotReplyTx is ChatbotReply inside tx.
func ChatbotReplyTx(ctx context.Context, tx *sql.Tx, userID, messageID string, after int64) (string, bool, error) {
	return chatbotReply(ctx, sqlc.New(tx), userID, messageID, after)
}

// SaveChatbotReplyTx stores the answer to a message, replacing an expired one.
func SaveChatbotReplyTx(ctx context.Context, tx *sql.Tx, userID, messageID, response string, nowMillis int64) error {
	if err := sqlc.New(tx).SaveChatbotReply(ctx, sqlc.SaveChatbotReplyParams{
		UserID: userID, MessageID: messageID, Response: response, CreatedAt: nowMillis,
	}); err != nil {
		return fmt.Errorf("save chatbot reply: %w", err)
	}
	return nil
}

// DeleteChatbotReplies removes the answers stored at or before the given time.
func (d *DB) DeleteChatbotReplies(ctx context.Context, beforeMillis int64) (int64, error) {
	n, err := d.WriteQ.DeleteChatbotReplies(ctx, beforeMillis)
	if err != nil {
		return 0, fmt.Errorf("delete old chatbot replies: %w", err)
	}
	return n, nil
}

// ChatbotIntentCounts counts the chatbot_asked events since weekSince by intent; Day
// counts those since daySince.
func (d *DB) ChatbotIntentCounts(ctx context.Context, daySince, weekSince int64) ([]ChatbotIntentCount, error) {
	rows, err := d.ReadQ.CountChatbotIntents(ctx, sqlc.CountChatbotIntentsParams{DaySince: daySince, WeekSince: weekSince})
	if err != nil {
		return nil, fmt.Errorf("count chatbot intents: %w", err)
	}
	out := make([]ChatbotIntentCount, len(rows))
	for i, r := range rows {
		out[i] = ChatbotIntentCount{Intent: r.Intent, Day: r.DayCount, Week: r.WeekCount}
	}
	return out, nil
}
