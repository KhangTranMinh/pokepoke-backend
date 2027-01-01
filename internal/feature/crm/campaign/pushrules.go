package campaign

// Luật của push (idea-crm.md §6), xét lại ngay trước MỖI lần gọi FCM: còn hạn, chiến dịch còn chạy, chưa đạt đích,
// còn nhận tin khuyến khích, ngoài giờ yên lặng, chưa quá giới hạn. In-app không bị giờ yên lặng và giới hạn.

import (
	"context"
	"fmt"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// Frequency limits of promotions per user, over all campaigns, in rolling
// windows.
const (
	MaxPushPerDay  = 2
	MaxPushPerWeek = 5
	pushDay        = 24 * time.Hour
	pushWeek       = 7 * pushDay
)

// Quiet hours, Vietnam time (journey.Zone): from 22:00 up to, not including,
// 08:00.
const (
	quietFromHour = 22
	quietToHour   = 8
)

// pausedRecheck is when a held message is looked at again.
const pausedRecheck = time.Minute

// quietUntil is when pushing is allowed again; false outside quiet hours.
func quietUntil(now time.Time) (time.Time, bool) {
	t := now.In(journey.Zone)
	day := t.Day()
	switch {
	case t.Hour() >= quietFromHour:
		day++
	case t.Hour() >= quietToHour:
		return time.Time{}, false
	}
	return time.Date(t.Year(), t.Month(), day, quietToHour, 0, 0, 0, journey.Zone), true
}

// pushDecision is what to do with a due push now: send it, wait, or give up.
type pushDecision struct {
	cancel string    // reason, "" = not given up
	wait   time.Time // zero = not delayed
}

func (s *Service) checkPush(ctx context.Context, q *sqlc.Queries, m sqlc.ListDuePushMessagesRow) (pushDecision, error) {
	now := s.clk.Now()
	if m.ExpiresAt <= millis(now) {
		return pushDecision{cancel: ReasonExpired}, nil
	}
	if m.Test != 0 {
		return pushDecision{}, nil
	}
	if m.Status != StatusRunning {
		return pushDecision{wait: now.Add(pausedRecheck)}, nil
	}
	u, err := q.GetCampaignUser(ctx, m.UserID)
	if err != nil {
		return pushDecision{}, fmt.Errorf("campaign user: %w", err)
	}
	if u.Demo != 0 {
		return pushDecision{cancel: ReasonUser}, nil
	}
	if m.GoalEvent != "" {
		if done, err := didSince(ctx, q, m.UserID, m.GoalEvent, m.OccurredAt); err != nil {
			return pushDecision{}, err
		} else if done {
			return pushDecision{cancel: ReasonGoal}, nil
		}
	}
	promotion := m.Category == CategoryPromotion
	if promotion && u.Promotions == 0 {
		return pushDecision{cancel: ReasonPreference}, nil
	}
	if until, quiet := quietUntil(now); quiet && !u.TestAccount {
		if millis(until) >= m.ExpiresAt {
			return pushDecision{cancel: ReasonQuietHours}, nil
		}
		return pushDecision{wait: until}, nil
	}
	// A retry of a message that already counts is not asked again.
	if !promotion || m.CountedAt != 0 {
		return pushDecision{}, nil
	}
	for _, l := range []struct {
		window time.Duration
		max    int64
	}{{pushDay, MaxPushPerDay}, {pushWeek, MaxPushPerWeek}} {
		n, err := q.CountPushesSince(ctx, sqlc.CountPushesSinceParams{UserID: m.UserID, Since: millis(now.Add(-l.window)), ExceptID: m.ID})
		if err != nil {
			return pushDecision{}, fmt.Errorf("count pushes: %w", err)
		}
		if n >= l.max {
			return pushDecision{cancel: ReasonFrequency}, nil
		}
	}
	return pushDecision{}, nil
}
