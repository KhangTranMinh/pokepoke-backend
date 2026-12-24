package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// Push send statuses (push_sends.status).
const (
	PushPending = "pending"
	PushSent    = "sent"
	PushFailed  = "failed"
)

// PushPokemon is a Pokémon picked for a push.
type PushPokemon struct {
	ID          int64
	Name        string
	ImageStatus string
}

// PickPushPokemon picks a random visible Pokémon that is not among the 50 most
// recent sends of topic. When the whole visible catalog is among them it falls
// back to any visible one. ok is false when the catalog has no visible item.
func (d *DB) PickPushPokemon(ctx context.Context, topic string) (p PushPokemon, ok bool, err error) {
	row, err := d.ReadQ.PickRandomPokemon(ctx, topic)
	if errors.Is(err, sql.ErrNoRows) {
		var fb sqlc.PickAnyPokemonRow
		fb, err = d.ReadQ.PickAnyPokemon(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return PushPokemon{}, false, nil
		}
		if err != nil {
			return PushPokemon{}, false, fmt.Errorf("pick any pokemon: %w", err)
		}
		return PushPokemon{ID: fb.ID, Name: fb.Name, ImageStatus: fb.ImageStatus}, true, nil
	}
	if err != nil {
		return PushPokemon{}, false, fmt.Errorf("pick random pokemon: %w", err)
	}
	return PushPokemon{ID: row.ID, Name: row.Name, ImageStatus: row.ImageStatus}, true, nil
}

// BeginPushSend records a pending send for (topic, slotAt). created is false
// when the slot already has a row (handled before): nothing is changed.
//
// Khóa chính là (topic, slot_at), nên chính DB bảo đảm mỗi mốc giờ chỉ gửi một lần:
// lần thêm thứ hai không tạo dòng nào và created = false.
func (d *DB) BeginPushSend(ctx context.Context, topic string, slotAt, pokemonID, nowMillis int64) (created bool, err error) {
	n, err := d.WriteQ.InsertPushSend(ctx, sqlc.InsertPushSendParams{
		Topic: topic, SlotAt: slotAt, PokemonID: pokemonID, CreatedAt: nowMillis, UpdatedAt: nowMillis,
	})
	if err != nil {
		return false, fmt.Errorf("insert push send: %w", err)
	}
	return n > 0, nil
}

// FinishPushSend marks the slot sent (with FCM's message id) or failed.
func (d *DB) FinishPushSend(ctx context.Context, topic string, slotAt int64, status, messageID string, nowMillis int64) error {
	err := d.WriteQ.FinishPushSend(ctx, sqlc.FinishPushSendParams{
		Status: status, MessageID: sql.NullString{String: messageID, Valid: messageID != ""},
		UpdatedAt: nowMillis, Topic: topic, SlotAt: slotAt,
	})
	if err != nil {
		return fmt.Errorf("finish push send: %w", err)
	}
	return nil
}

// DeletePushSendsBefore deletes rows whose slot is older than beforeMillis.
func (d *DB) DeletePushSendsBefore(ctx context.Context, beforeMillis int64) (int64, error) {
	n, err := d.WriteQ.DeletePushSendsBefore(ctx, beforeMillis)
	if err != nil {
		return 0, fmt.Errorf("delete old push sends: %w", err)
	}
	return n, nil
}
