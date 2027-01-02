package campaign

// Phía app (api.md §21.1–§21.3): lấy tin, báo đã hiện / bấm / đóng, bật tắt tin khuyến khích. Server tự ghi sự kiện
// inapp_* trong cùng transaction, mỗi hành động một lần.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// maxMessages of one answer.
const maxMessages = 5

// Message is one in-app message as the app gets it (api.md §21.1).
type Message struct {
	ID         string  `json:"id"`
	Category   string  `json:"category"`
	Template   string  `json:"template"`
	Title      string  `json:"title"`
	Body       string  `json:"body"`
	ImageURL   *string `json:"imageUrl"`
	ButtonText string  `json:"buttonText"`
	Link       *string `json:"link"`
	ExpiresAt  string  `json:"expiresAt"`
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// values are the personal variables of an account and its locale; all empty for
// an account that is gone.
func (s *Service) values(ctx context.Context, userID string) (map[string]string, string, error) {
	v, err := s.store.Reading().GetMessageValues(ctx, userID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, "", fmt.Errorf("message values: %w", err)
	}
	return map[string]string{VarName: v.DisplayName, VarCredit: v.Credit, VarReward: v.RewardName}, v.Locale, nil
}

// Messages returns what waits for userID, service messages first. A message
// whose goal the user has reached since is cancelled instead.
func (s *Service) Messages(ctx context.Context, userID string) ([]Message, error) {
	out := []Message{}
	stop, err := s.Stopped(ctx)
	if err != nil || stop.On {
		return out, err
	}
	q := s.store.Reading()
	rows, err := q.ListDeliverableMessages(ctx, sqlc.ListDeliverableMessagesParams{UserID: userID, Now: millis(s.clk.Now())})
	if err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
	}
	values, locale, err := s.values(ctx, userID)
	if err != nil {
		return nil, err
	}
	var done []string
	for _, m := range rows {
		if len(out) == maxMessages {
			break
		}
		if m.Test == 0 && m.GoalEvent != "" {
			did, err := didSince(ctx, q, userID, m.GoalEvent, m.OccurredAt)
			if err != nil {
				return nil, err
			}
			if did {
				done = append(done, m.ID)
				continue
			}
		}
		content, err := decodeContent(m.Content)
		if err != nil {
			s.log.ErrorContext(ctx, "campaigns: content can not be read", "campaignId", m.CampaignID, "error", err)
			continue
		}
		text := content.For(locale)
		out = append(out, Message{
			ID: m.ID, Category: m.Category, Template: m.Template,
			Title: text.Render(text.Title, values), Body: text.Render(text.Body, values), ButtonText: text.Render(text.Button, values),
			ImageURL: nilIfEmpty(m.ImageUrl), Link: nilIfEmpty(m.Link), ExpiresAt: time.UnixMilli(m.ExpiresAt).UTC().Format(time.RFC3339),
		})
	}
	if len(done) > 0 {
		err := s.store.InTx(ctx, func(tx *sql.Tx) error {
			for _, id := range done {
				if err := sqlc.New(tx).CancelMessage(ctx, sqlc.CancelMessageParams{ID: id, Reason: ReasonGoal, At: millis(s.clk.Now())}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("cancel reached messages: %w", err)
		}
	}
	s.refresh(ctx, userID)
	return out, nil
}

// Actions of api.md §21.2.
const (
	Shown     = "shown"
	Clicked   = "clicked"
	Dismissed = "dismissed"
)

// RecordAction records what the user did with a message of theirs, once per action;
// ErrNotFound for an unknown message or one of somebody else.
func (s *Service) RecordAction(ctx context.Context, userID, id, action string, client httpx.Client) error {
	now := millis(s.clk.Now())
	err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		q := sqlc.New(tx)
		m, err := q.GetUserMessage(ctx, sqlc.GetUserMessageParams{ID: id, UserID: userID})
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var changed int64
		var name string
		switch action {
		case Shown:
			name = events.InAppShown
			changed, err = q.MarkMessageShown(ctx, sqlc.MarkMessageShownParams{ID: id, At: now})
		case Clicked:
			name = events.InAppClicked
			changed, err = q.MarkMessageClicked(ctx, sqlc.MarkMessageClickedParams{ID: id, At: now})
		case Dismissed:
			name = events.InAppDismissed
			changed, err = q.MarkMessageDismissed(ctx, sqlc.MarkMessageDismissedParams{ID: id, At: now})
		default:
			return fmt.Errorf("unknown action %q", action)
		}
		if err != nil || changed == 0 {
			return err
		}
		// The user has seen it here: the same message is not pushed any more.
		if err := q.CancelEntryChannel(ctx, sqlc.CancelEntryChannelParams{EntryID: m.EntryID, Channel: channelPush, Reason: ReasonSeenInApp, At: now}); err != nil {
			return err
		}
		return s.recorder.Record(ctx, tx, events.Event{Name: name, UserID: userID, InstallationID: client.InstallationID,
			SessionID: client.SessionID, Properties: map[string]any{"messageId": id, "campaignId": m.CampaignID}})
	})
	if err != nil {
		return fmt.Errorf("message %s: %w", action, err)
	}
	s.refresh(ctx, userID)
	return nil
}

// Promotions is the preference of api.md §21.3; true until switched off.
func (s *Service) Promotions(ctx context.Context, userID string) (bool, error) {
	v, err := s.store.Reading().GetPromotions(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("read preferences: %w", err)
	}
	return v != 0, nil
}

// SetPromotions stores the preference. Off: no promotion is sent or delivered.
func (s *Service) SetPromotions(ctx context.Context, userID string, on bool) error {
	err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		q := sqlc.New(tx)
		if _, err := q.GetCampaignUser(ctx, userID); errors.Is(err, sql.ErrNoRows) {
			return ErrUnknownUser
		} else if err != nil {
			return err
		}
		var v int64
		if on {
			v = 1
		}
		return q.SetPromotions(ctx, sqlc.SetPromotionsParams{UserID: userID, Promotions: v, UpdatedAt: millis(s.clk.Now())})
	})
	if err != nil {
		return fmt.Errorf("save preferences: %w", err)
	}
	s.refresh(ctx, userID)
	return nil
}
