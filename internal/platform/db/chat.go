package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// ChatSignature is compared to decide whether the chat index must be rebuilt
// (see the ChatSignature query).
type ChatSignature struct {
	Details, NewestDetail, NewestCatalog, Images, ImageIDs int64
}

// ChatPokemon is one visible catalog row with its stored detail payload
// ("" when the detail is not cached yet).
type ChatPokemon struct {
	ListedPokemon
	Payload string
}

// ChatSignature reads the current signature of the chat index sources.
func (d *DB) ChatSignature(ctx context.Context) (ChatSignature, error) {
	r, err := d.ReadQ.ChatSignature(ctx)
	if err != nil {
		return ChatSignature{}, fmt.Errorf("chat signature: %w", err)
	}
	return ChatSignature{Details: r.Details, NewestDetail: r.NewestDetail, NewestCatalog: r.NewestCatalog, Images: r.Images, ImageIDs: r.ImageIds}, nil
}

// ChatCatalog returns the visible catalog in PokeAPI order with details.
func (d *DB) ChatCatalog(ctx context.Context) ([]ChatPokemon, error) {
	rows, err := d.ReadQ.ListChatPokemon(ctx)
	if err != nil {
		return nil, fmt.Errorf("chat catalog: %w", err)
	}
	out := make([]ChatPokemon, len(rows))
	for i, r := range rows {
		out[i] = ChatPokemon{
			ListedPokemon: ListedPokemon{ID: r.ID, Name: r.Name, Types: r.Types, ImageStatus: r.ImageStatus},
			Payload:       r.Payload,
		}
	}
	return out, nil
}

// ChatIntentCount is how often one intent was answered lately.
type ChatIntentCount struct {
	Intent    string
	Day, Week int64
}

func chatReply(ctx context.Context, q *sqlc.Queries, userID, messageID string, after int64) (string, bool, error) {
	s, err := q.GetChatReply(ctx, sqlc.GetChatReplyParams{UserID: userID, MessageID: messageID, After: after})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", false, nil
	case err != nil:
		return "", false, fmt.Errorf("get chat reply: %w", err)
	}
	return s, true, nil
}

// ChatReply returns the answer stored for a message of userID after the given
// time; false when there is none.
func (d *DB) ChatReply(ctx context.Context, userID, messageID string, after int64) (string, bool, error) {
	return chatReply(ctx, d.ReadQ, userID, messageID, after)
}

// ChatReplyTx is ChatReply inside tx.
func ChatReplyTx(ctx context.Context, tx *sql.Tx, userID, messageID string, after int64) (string, bool, error) {
	return chatReply(ctx, sqlc.New(tx), userID, messageID, after)
}

// SaveChatReplyTx stores the answer to a message, replacing an expired one.
func SaveChatReplyTx(ctx context.Context, tx *sql.Tx, userID, messageID, response string, nowMillis int64) error {
	if err := sqlc.New(tx).SaveChatReply(ctx, sqlc.SaveChatReplyParams{
		UserID: userID, MessageID: messageID, Response: response, CreatedAt: nowMillis,
	}); err != nil {
		return fmt.Errorf("save chat reply: %w", err)
	}
	return nil
}

// DeleteChatReplies removes the answers stored at or before the given time.
func (d *DB) DeleteChatReplies(ctx context.Context, beforeMillis int64) (int64, error) {
	n, err := d.WriteQ.DeleteChatReplies(ctx, beforeMillis)
	if err != nil {
		return 0, fmt.Errorf("delete old chat replies: %w", err)
	}
	return n, nil
}

// ChatIntentCounts counts the chat_asked events since weekSince by intent; Day
// counts those since daySince.
func (d *DB) ChatIntentCounts(ctx context.Context, daySince, weekSince int64) ([]ChatIntentCount, error) {
	rows, err := d.ReadQ.CountChatIntents(ctx, sqlc.CountChatIntentsParams{DaySince: daySince, WeekSince: weekSince})
	if err != nil {
		return nil, fmt.Errorf("count chat intents: %w", err)
	}
	out := make([]ChatIntentCount, len(rows))
	for i, r := range rows {
		out[i] = ChatIntentCount{Intent: r.Intent, Day: r.DayCount, Week: r.WeekCount}
	}
	return out, nil
}
