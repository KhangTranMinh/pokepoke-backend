package campaign

// Gửi một tin push tới từng máy, nhiều nhất một lần mỗi máy:
//  1. transaction "nhận việc": xét luật, ghi mỗi máy là 'sending', dời next_try_at (lượt khác bỏ qua);
//  2. gọi FCM, không có transaction;
//  3. ghi kết quả ngay sau mỗi máy.
// Dòng 'sending' còn lại ở lượt sau = server dừng giữa chừng: không biết đã gửi chưa → 'unknown', không gửi lại.
// Chỉ gửi lại khi FCM chắc chắn chưa nhận (429, 503, không kết nối được) hoặc lỗi cấu hình.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/push"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// Delivery states of one device.
const (
	deliverySending = "sending"
	deliveryRetry   = "retry"
	deliverySent    = "sent"
	deliveryUnknown = "unknown"
	deliveryDead    = "dead"
	deliveryGone    = "gone" // the token was removed before a retry
)

// Values of campaign_messages.push_error.
const (
	errorUnknown   = "unknown"
	errorTemporary = "temporary"
	errorConfig    = "config"
)

const (
	sendTimeout = 10 * time.Second
	// claimFor keeps other passes away from a message being sent.
	claimFor     = 5 * time.Minute
	retryFirst   = 30 * time.Second
	retryMax     = 30 * time.Minute
	configRetry  = 5 * time.Minute
	maxFCMExpiry = 28 * 24 * time.Hour
	pushType     = "crm_message"
)

type pushTarget struct {
	installationID, token string
	attempts              int64
}

type pushPlan struct {
	targets []pushTarget
	data    map[string]string
}

// claimPush settles a due message inside tx: nil = nothing to send now.
func (s *Service) claimPush(ctx context.Context, q *sqlc.Queries, m sqlc.ListDuePushMessagesRow) (*pushPlan, error) {
	state, err := q.GetCrmState(ctx)
	if err != nil || state.Stopped != 0 {
		return nil, err
	}
	// Read again: it may have been paused or cancelled since it was listed.
	c, err := getRow(ctx, q, m.CampaignID)
	if err != nil {
		return nil, err
	}
	m.Status = c.Status
	now := millis(s.clk.Now())
	r, err := s.checkPush(ctx, q, m)
	if err != nil {
		return nil, err
	}
	if r.cancel != "" {
		return nil, s.finishPush(ctx, q, m, r.cancel)
	}
	if !r.wait.IsZero() {
		return nil, q.DelayPush(ctx, sqlc.DelayPushParams{ID: m.ID, NextTryAt: millis(r.wait)})
	}
	n, err := q.ClaimPush(ctx, sqlc.ClaimPushParams{ID: m.ID, At: now, NextTryAt: now + claimFor.Milliseconds()})
	if err != nil || n == 0 {
		return nil, err
	}
	devices, err := q.ListPushDevices(ctx, sqlc.ListPushDevicesParams{UserID: m.UserID, Now: now})
	if err != nil {
		return nil, fmt.Errorf("list devices: %w", err)
	}
	earlier, err := q.ListDeliveries(ctx, m.ID)
	if err != nil {
		return nil, fmt.Errorf("list deliveries: %w", err)
	}
	tokens := map[string]string{}
	for _, d := range devices {
		tokens[d.InstallationID] = d.Token
	}
	plan := &pushPlan{}
	if len(earlier) == 0 {
		for _, d := range devices {
			plan.targets = append(plan.targets, pushTarget{d.InstallationID, d.Token, 1})
		}
	}
	for _, d := range earlier {
		token, reachable := tokens[d.InstallationID]
		switch {
		case d.State == deliverySending:
			d.State = deliveryUnknown
		case d.State == deliveryRetry && !reachable:
			d.State = deliveryGone
		case d.State == deliveryRetry && d.NextTryAt <= now:
			plan.targets = append(plan.targets, pushTarget{d.InstallationID, token, d.Attempts + 1})
			continue
		default:
			continue
		}
		if err := saveDelivery(ctx, q, m.ID, d.InstallationID, d.State, d.Attempts, 0, now); err != nil {
			return nil, err
		}
	}
	if len(plan.targets) == 0 {
		return nil, s.settlePush(ctx, q, m)
	}
	for _, t := range plan.targets {
		if err := saveDelivery(ctx, q, m.ID, t.installationID, deliverySending, t.attempts, 0, now); err != nil {
			return nil, err
		}
	}
	plan.data, err = s.pushData(ctx, q, m)
	return plan, err
}

// pushData is the data-only payload of api.md §21.4; every value is a string.
func (s *Service) pushData(ctx context.Context, q *sqlc.Queries, m sqlc.ListDuePushMessagesRow) (map[string]string, error) {
	content, err := decodeContent(m.Content)
	if err != nil {
		return nil, fmt.Errorf("content of campaign %d: %w", m.CampaignID, err)
	}
	v, err := q.GetMessageValues(ctx, m.UserID)
	if err != nil {
		return nil, fmt.Errorf("message values: %w", err)
	}
	values := map[string]string{VarName: v.DisplayName, VarCredit: v.Credit, VarReward: v.RewardName}
	text := content.For(v.Locale)
	return map[string]string{
		"type": pushType, "messageId": m.ID, "category": m.Category,
		"title": text.Render(text.Title, values), "body": text.Render(text.Body, values),
		"imageUrl": m.ImageUrl, "link": m.Link,
	}, nil
}

// deliver calls FCM for every target, outside any transaction.
func (s *Service) deliver(ctx context.Context, sender push.Sender, m sqlc.ListDuePushMessagesRow, plan *pushPlan) error {
	ttl := min(time.UnixMilli(m.ExpiresAt).Sub(s.clk.Now()), maxFCMExpiry)
	for _, t := range plan.targets {
		sendCtx, cancel := context.WithTimeout(ctx, sendTimeout)
		_, sendErr := sender.Send(sendCtx, push.Message{Token: t.token, Data: plan.data, TTL: ttl})
		cancel()
		if sendErr != nil {
			// The token is in no error of the sender; keep it that way.
			s.log.WarnContext(ctx, "campaign push failed", "messageId", m.ID,
				"error", strings.ReplaceAll(sendErr.Error(), t.token, "[token]"))
		}
		// The call is made: record it even when the server is stopping.
		err := s.store.InTx(context.WithoutCancel(ctx), func(tx *sql.Tx) error {
			return s.recordDelivery(context.WithoutCancel(ctx), sqlc.New(tx), m, t, sendErr)
		})
		if err != nil {
			return fmt.Errorf("record delivery: %w", err)
		}
	}
	return s.store.InTx(context.WithoutCancel(ctx), func(tx *sql.Tx) error {
		return s.settlePush(context.WithoutCancel(ctx), sqlc.New(tx), m)
	})
}

func (s *Service) recordDelivery(ctx context.Context, q *sqlc.Queries, m sqlc.ListDuePushMessagesRow, t pushTarget, sendErr error) error {
	now := millis(s.clk.Now())
	state, next, kind := deliveryUnknown, int64(0), errorUnknown
	switch {
	case sendErr == nil:
		state, kind = deliverySent, ""
		if err := q.MarkPushAccepted(ctx, sqlc.MarkPushAcceptedParams{ID: m.ID, At: now}); err != nil {
			return err
		}
	case errors.Is(sendErr, push.ErrDeadToken):
		state, kind = deliveryDead, ""
		if err := q.DeleteDeadToken(ctx, sqlc.DeleteDeadTokenParams{InstallationID: t.installationID, Token: t.token}); err != nil {
			return err
		}
	case errors.Is(sendErr, push.ErrPermanent):
		state, next, kind = deliveryRetry, now+configRetry.Milliseconds(), errorConfig
	case errors.Is(sendErr, push.ErrNotSent):
		wait := time.Duration(math.Min(float64(retryMax), float64(retryFirst)*math.Pow(2, float64(t.attempts-1))))
		state, next, kind = deliveryRetry, now+wait.Milliseconds(), errorTemporary
	}
	if kind != "" {
		if err := q.RetryPush(ctx, sqlc.RetryPushParams{ID: m.ID, NextTryAt: now + claimFor.Milliseconds(), PushError: kind}); err != nil {
			return err
		}
	}
	return saveDelivery(ctx, q, m.ID, t.installationID, state, t.attempts, next, now)
}

func saveDelivery(ctx context.Context, q *sqlc.Queries, messageID, installationID, state string, attempts, next, now int64) error {
	err := q.SaveDelivery(ctx, sqlc.SaveDeliveryParams{MessageID: messageID, InstallationID: installationID, State: state,
		Attempts: attempts, NextTryAt: next, UpdatedAt: now})
	if err != nil {
		return fmt.Errorf("save delivery: %w", err)
	}
	return nil
}

// settlePush looks at the devices of a message: still retrying, or finished.
func (s *Service) settlePush(ctx context.Context, q *sqlc.Queries, m sqlc.ListDuePushMessagesRow) error {
	rows, err := q.ListDeliveries(ctx, m.ID)
	if err != nil {
		return fmt.Errorf("list deliveries: %w", err)
	}
	next := int64(0)
	for _, d := range rows {
		if d.State == deliveryRetry && (next == 0 || d.NextTryAt < next) {
			next = d.NextTryAt
		}
	}
	if next > 0 {
		// The kind of the last failure was stored with its delivery.
		cur, err := q.GetPushTimes(ctx, m.ID)
		if err != nil {
			return fmt.Errorf("read message: %w", err)
		}
		return q.RetryPush(ctx, sqlc.RetryPushParams{ID: m.ID, NextTryAt: next, PushError: cur.PushError})
	}
	return s.finishPush(ctx, q, m, "")
}

// finishPush closes a message: sent, maybe sent, or never sent (with why).
func (s *Service) finishPush(ctx context.Context, q *sqlc.Queries, m sqlc.ListDuePushMessagesRow, reason string) error {
	rows, err := q.ListDeliveries(ctx, m.ID)
	if err != nil {
		return fmt.Errorf("list deliveries: %w", err)
	}
	now := millis(s.clk.Now())
	p := sqlc.FinishPushParams{ID: m.ID}
	sent, maybe := false, false
	for _, d := range rows {
		sent = sent || d.State == deliverySent
		maybe = maybe || d.State == deliverySending || d.State == deliveryUnknown
	}
	cur, err := q.GetPushTimes(ctx, m.ID)
	if err != nil {
		return fmt.Errorf("read message: %w", err)
	}
	switch {
	case sent || cur.SentAt > 0:
		p.SentAt, p.CountedAt = cur.SentAt, cur.CountedAt
	case maybe:
		p.PushError, p.CountedAt = errorUnknown, cur.CountedAt
	default:
		if reason == "" {
			reason = ReasonNoDevice
		}
		p.CancelledAt, p.CancelReason = now, reason
	}
	return q.FinishPush(ctx, p)
}
