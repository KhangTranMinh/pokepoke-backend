package campaign_test

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/campaign"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/push"
)

// fakeSender records what would go to FCM; next holds the answers to give first.
type fakeSender struct {
	mu   sync.Mutex
	sent []push.Message
	next []error
}

func (f *fakeSender) Send(_ context.Context, m push.Message) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, m)
	if len(f.next) > 0 {
		err := f.next[0]
		f.next = f.next[1:]
		if err != nil {
			return "", err
		}
	}
	return "id", nil
}

func (f *fakeSender) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.sent) }

// phone signs userID in on an installation and registers its token.
func (e *env) phone(userID, install string) {
	e.t.Helper()
	e.exec(`INSERT INTO sessions (id, user_id, token_hash, created_at, last_used_at, expires_at) VALUES (?, ?, randomblob(32), 0, 0, ?)`,
		"s-"+install, userID, e.clk.Now().Add(365*24*time.Hour).UnixMilli())
	err := push.NewTokens(e.db, e.clk).Register(e.t.Context(), push.Registration{UserID: userID, SessionID: "s-" + install,
		InstallationID: install, Token: "token-" + install})
	if err != nil {
		e.t.Fatal(err)
	}
}

// member is an account with a phone that no campaign of the test holds back.
func (e *env) member(prefix string) string {
	e.t.Helper()
	for i := 0; ; i++ {
		id := fmt.Sprintf("%s%d", prefix, i)
		held := false
		for c := int64(1); c <= 8; c++ {
			held = held || campaign.InControl(c, id)
		}
		if !held {
			e.user(id, "vi")
			e.phone(id, "inst-"+id)
			return id
		}
	}
}

// pushOnly is "cart_added, push at once", a promotion.
func pushOnly(name string) campaign.Definition {
	d := behaviour(name)
	d.InApp, d.Push, d.Wait, d.Goal, d.Category = false, true, 0, "", campaign.CategoryPromotion
	return d
}

// trigger makes the trigger happen, decides it and pushes what is due.
func (e *env) trigger(userID string, s *fakeSender) {
	e.t.Helper()
	e.clk.Advance(time.Millisecond)
	e.did(userID, events.CartAdded)
	e.run()
	e.push(s)
}

func (e *env) push(s push.Sender) {
	e.t.Helper()
	if err := e.svc.PushOnce(e.t.Context(), s); err != nil {
		e.t.Fatal(err)
	}
}

// at moves the clock forward to the next hh:mm in Vietnam.
func (e *env) at(hour, minute int) {
	now := e.clk.Now().In(journey.Zone)
	t := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, journey.Zone)
	if !t.After(now) {
		t = t.AddDate(0, 0, 1)
	}
	e.clk.Advance(t.Sub(now))
}

// pushes is "state error cancel" of every push row of a user, oldest first.
func (e *env) pushes(userID string) string {
	e.t.Helper()
	rows, err := e.db.Read.QueryContext(e.t.Context(), `SELECT CASE WHEN cancelled_at > 0 THEN 'cancelled ' || cancel_reason
		WHEN sent_at > 0 THEN 'sent' WHEN push_error <> '' THEN send_state || ' ' || push_error ELSE send_state END
		FROM campaign_messages WHERE user_id = ? AND channel = 'push' ORDER BY id`, userID)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := ""
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			e.t.Fatal(err)
		}
		if out != "" {
			out += ", "
		}
		out += s
	}
	if err := rows.Err(); err != nil {
		e.t.Fatal(err)
	}
	return out
}
