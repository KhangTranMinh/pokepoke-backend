package events

// User mở một push của CRM: báo cho campaign.

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// PushOpenedHandler is told that userID opened the CRM push messageID, inside
// the transaction that stores the event. The returned function runs after it.
type PushOpenedHandler func(ctx context.Context, tx *sql.Tx, userID, messageID string) (func(), error)

// OnPushOpened sets the handler; call it before serving.
func (s *Service) OnPushOpened(h PushOpenedHandler) { s.pushOpened = h }

func (s *Service) handlePushOpened(ctx context.Context, tx *sql.Tx, e db.Event) (func(), error) {
	if s.pushOpened == nil || e.Name != PushOpened || e.UserID == "" {
		return nil, nil
	}
	var props struct {
		MessageID string `json:"messageId"`
	}
	if err := json.Unmarshal([]byte(e.Properties), &props); err != nil || props.MessageID == "" {
		return nil, nil // the push of a topic
	}
	return s.pushOpened(ctx, tx, e.UserID, props.MessageID)
}
