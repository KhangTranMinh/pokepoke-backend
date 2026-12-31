package campaign

// Ai đang có tin chờ, giữ trong RAM (design.md §13.8) để header X-InApp-Pending không tốn truy vấn nào mỗi request.
// DB là nguồn gốc: sau mỗi thay đổi đọc lại (một user, hoặc tất cả), và job đọc lại mỗi lượt.

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

type pending struct {
	load sync.Mutex // one reload at a time, so an older read can not overwrite a newer one

	mu    sync.RWMutex
	until map[string]int64 // user → expiry of the last message to expire
	// instant: event names that trigger a running campaign without a wait.
	instant map[string]bool
}

// reload reads everything again.
func (s *Service) reload(ctx context.Context) error {
	s.pending.load.Lock()
	defer s.pending.load.Unlock()
	q := s.store.Reading()
	rows, err := q.ListPendingUsers(ctx, sqlc.ListPendingUsersParams{Now: millis(s.clk.Now())})
	if err != nil {
		return fmt.Errorf("load pending messages: %w", err)
	}
	running, err := q.ListRunningCampaigns(ctx, MaxCampaigns)
	if err != nil {
		return fmt.Errorf("load running campaigns: %w", err)
	}
	until := make(map[string]int64, len(rows))
	for _, r := range rows {
		until[r.UserID] = r.ExpiresAt
	}
	instant := map[string]bool{}
	for _, c := range running {
		if c.Kind == KindBehaviour && c.WaitSeconds == 0 {
			name, _, _ := journey.StepEvent(c.TriggerEvent)
			instant[name] = true
		}
	}
	s.pending.mu.Lock()
	defer s.pending.mu.Unlock()
	s.pending.until, s.pending.instant = until, instant
	return nil
}

// reloadAfterWrite: the change is committed, so a failure only delays the
// header until the next pass of the job.
func (s *Service) reloadAfterWrite(ctx context.Context) {
	if err := s.reload(context.WithoutCancel(ctx)); err != nil {
		s.log.ErrorContext(ctx, "campaigns: reload failed", "error", err)
	}
}

// refresh reads one user again.
func (s *Service) refresh(ctx context.Context, userID string) {
	s.pending.load.Lock()
	defer s.pending.load.Unlock()
	rows, err := s.store.Reading().ListPendingUsers(context.WithoutCancel(ctx), sqlc.ListPendingUsersParams{UserID: userID, Now: millis(s.clk.Now())})
	if err != nil {
		s.log.ErrorContext(ctx, "campaigns: refresh failed", "error", err)
		return
	}
	s.pending.mu.Lock()
	defer s.pending.mu.Unlock()
	if len(rows) == 0 {
		delete(s.pending.until, userID)
		return
	}
	s.pending.until[userID] = rows[0].ExpiresAt
}

// Pending reports whether userID has a message to fetch.
func (s *Service) Pending(userID string) bool {
	s.pending.mu.RLock()
	defer s.pending.mu.RUnlock()
	until, ok := s.pending.until[userID]
	return ok && until > s.clk.Now().UnixMilli()
}

func (s *Service) isInstant(name string) bool {
	s.pending.mu.RLock()
	defer s.pending.mu.RUnlock()
	return s.pending.instant[name]
}

// instantWindow is how far back the request that triggered looks.
const instantWindow = 10 * time.Minute
