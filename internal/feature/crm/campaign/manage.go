package campaign

// Phần /admin gọi: danh sách kèm số liệu, lưu, đổi trạng thái, dừng khẩn cấp.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/segment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// Numbers of one campaign, test messages left out. Waiting to Blocked count
// entries (people); the others count messages of one channel.
type Numbers struct {
	Waiting, Sent, Control, Blocked int64
	Shown, Clicked                  int64 // in-app
	Pushed, Opened, Dropped         int64 // push: accepted by FCM, opened, never sent
}

func flag(v bool) int64 {
	if v {
		return 1
	}
	return 0
}

// Campaign is a stored campaign. Err is set when its content can not be read.
type Campaign struct {
	ID, Revision int64
	Definition
	Status    string
	Err       error
	StartedAt time.Time
	UpdatedAt time.Time
	UpdatedBy string
	Numbers   Numbers
}

func fromMillis(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

func toMillis(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func definitionOf(r sqlc.Campaign) (Definition, error) {
	content, err := decodeContent(r.Content)
	return Definition{
		Name: r.Name, Kind: r.Kind, SegmentID: r.SegmentID, SendAt: fromMillis(r.SendAt), Trigger: r.TriggerEvent,
		Wait: time.Duration(r.WaitSeconds) * time.Second, Goal: r.GoalEvent, Category: r.Category, Template: r.Template,
		Content: content, Link: r.Link, ImageURL: r.ImageUrl, Expiry: time.Duration(r.ExpirySeconds) * time.Second, InApp: r.ChannelInapp != 0, Push: r.ChannelPush != 0,
	}, err
}

func fromRow(r sqlc.Campaign) Campaign {
	c := Campaign{ID: r.ID, Revision: r.Revision, Status: r.Status, StartedAt: fromMillis(r.StartedAt), UpdatedAt: fromMillis(r.UpdatedAt), UpdatedBy: r.UpdatedBy}
	c.Definition, c.Err = definitionOf(r)
	return c
}

func getRow(ctx context.Context, q *sqlc.Queries, id int64) (sqlc.Campaign, error) {
	r, err := q.GetCampaign(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, fmt.Errorf("get campaign: %w", err)
	}
	return r, nil
}

// Get returns one campaign (without numbers) or ErrNotFound.
func (s *Service) Get(ctx context.Context, id int64) (Campaign, error) {
	r, err := getRow(ctx, s.store.Reading(), id)
	if err != nil {
		return Campaign{}, err
	}
	return fromRow(r), nil
}

// List returns every campaign with its numbers, ended ones last.
func (s *Service) List(ctx context.Context) ([]Campaign, error) {
	q := s.store.Reading()
	rows, err := q.ListCampaigns(ctx, MaxCampaigns)
	if err != nil {
		return nil, fmt.Errorf("list campaigns: %w", err)
	}
	states, err := q.CountEntriesByState(ctx)
	if err != nil {
		return nil, fmt.Errorf("count entries: %w", err)
	}
	actions, err := q.CountMessageActions(ctx)
	if err != nil {
		return nil, fmt.Errorf("count messages: %w", err)
	}
	numbers := map[int64]*Numbers{}
	of := func(id int64) *Numbers {
		if numbers[id] == nil {
			numbers[id] = &Numbers{}
		}
		return numbers[id]
	}
	for _, c := range states {
		n := of(c.CampaignID)
		switch c.State {
		case StateWaiting:
			n.Waiting = c.Total
		case StateSent:
			n.Sent = c.Total
		case StateControl:
			n.Control = c.Total
		case StateBlocked:
			n.Blocked = c.Total
		}
	}
	for _, a := range actions {
		n := of(a.CampaignID)
		n.Shown, n.Clicked, n.Pushed, n.Opened, n.Dropped = a.Shown, a.Clicked, a.Pushed, a.Opened, a.Dropped
	}
	out := make([]Campaign, len(rows))
	for i, r := range rows {
		out[i] = fromRow(r)
		out[i].Numbers = *of(r.ID)
	}
	return out, nil
}

// Change is a campaign to store.
type Change struct {
	ID       int64 // 0 = a new draft
	Revision int64 // of the campaign the form was made from
	Definition
	Actor string
}

// lockedChange names the first field that can not change once a campaign has
// started: its audience and timing stay, so that its numbers mean one thing.
func lockedChange(old, d Definition) string {
	switch {
	case old.Kind != d.Kind:
		return FieldKind
	case old.SegmentID != d.SegmentID:
		return FieldSegment
	// A one-off started "now" has its start time stored: an empty field keeps it.
	case !d.SendAt.IsZero() && !old.SendAt.Truncate(time.Minute).Equal(d.SendAt.Truncate(time.Minute)):
		return FieldSendAt
	case old.Trigger != d.Trigger:
		return FieldTrigger
	case old.Wait != d.Wait:
		return FieldWait
	case old.Goal != d.Goal:
		return FieldGoal
	case old.Category != d.Category:
		return FieldCategory
	case old.InApp != d.InApp || old.Push != d.Push:
		return FieldChannel
	}
	return ""
}

// Save creates a draft, or changes a draft or a paused campaign, and returns
// its id.
func (s *Service) Save(ctx context.Context, c Change) (int64, error) {
	d := c.normalize()
	if err := d.Validate(); err != nil {
		return 0, err
	}
	content, err := d.Content.encode()
	if err != nil {
		return 0, fmt.Errorf("encode content: %w", err)
	}
	id, now := c.ID, millis(s.clk.Now())
	err = s.store.InTx(ctx, func(tx *sql.Tx) error {
		q := sqlc.New(tx)
		sendAt := toMillis(d.SendAt)
		if c.ID != 0 {
			old, err := getRow(ctx, q, c.ID)
			if err != nil {
				return err
			}
			if old.Revision != c.Revision {
				return ErrStale
			}
			switch old.Status {
			case StatusDraft:
			case StatusPaused:
				was, err := definitionOf(old)
				if err != nil {
					return fmt.Errorf("stored content: %w", err)
				}
				if field := lockedChange(was, d); field != "" {
					return ValidationError{field: "can not change after the campaign has started; end it and make a new one"}
				}
				sendAt = old.SendAt
			default:
				return ErrStatus
			}
		}
		if n, err := q.CountCampaignsNamed(ctx, sqlc.CountCampaignsNamedParams{Name: d.Name, ID: c.ID}); err != nil {
			return fmt.Errorf("check campaign name: %w", err)
		} else if n > 0 {
			return ErrNameTaken
		}
		// Checked in this transaction, so the segment can not be deleted in between.
		if err := checkSegment(ctx, tx, d.SegmentID); err != nil {
			return err
		}
		if c.ID != 0 {
			return q.UpdateCampaign(ctx, sqlc.UpdateCampaignParams{
				ID: c.ID, Name: d.Name, Kind: d.Kind, SegmentID: d.SegmentID, SendAt: sendAt, TriggerEvent: d.Trigger,
				WaitSeconds: int64(d.Wait / time.Second), GoalEvent: d.Goal, Category: d.Category, Template: d.Template,
				Content: content, Link: d.Link, ImageUrl: d.ImageURL, ExpirySeconds: int64(d.Expiry / time.Second), ChannelInapp: flag(d.InApp), ChannelPush: flag(d.Push), At: now, Actor: c.Actor,
			})
		}
		n, err := q.CountCampaigns(ctx)
		if err != nil {
			return fmt.Errorf("count campaigns: %w", err)
		}
		if n >= MaxCampaigns {
			return ErrTooMany
		}
		id, err = q.InsertCampaign(ctx, sqlc.InsertCampaignParams{
			Name: d.Name, Kind: d.Kind, SegmentID: d.SegmentID, SendAt: sendAt, TriggerEvent: d.Trigger,
			WaitSeconds: int64(d.Wait / time.Second), GoalEvent: d.Goal, Category: d.Category, Template: d.Template,
			Content: content, Link: d.Link, ImageUrl: d.ImageURL, ExpirySeconds: int64(d.Expiry / time.Second), ChannelInapp: flag(d.InApp), ChannelPush: flag(d.Push), At: now, Actor: c.Actor,
		})
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("save campaign: %w", err)
	}
	// A paused campaign's test messages may be waiting; nothing else changes for the apps.
	s.reloadAfterWrite(ctx)
	return id, nil
}

func checkSegment(ctx context.Context, tx *sql.Tx, id int64) error {
	if id == 0 {
		return nil
	}
	row, found, err := db.SegmentTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if !found {
		return ValidationError{FieldSegment: "this segment does not exist"}
	}
	if _, err := segment.Decode(row.Definition); err != nil {
		return ValidationError{FieldSegment: "the conditions of this segment can not be read"}
	}
	return nil
}

// Actions of SetStatus.
const (
	ActionStart = "start" // also resumes
	ActionPause = "pause"
	ActionEnd   = "end"
)

// SetStatus moves a campaign: draft → running ⇄ paused → ended. Ending also
// cancels what is waiting.
func (s *Service) SetStatus(ctx context.Context, id, revision int64, action, actor string) error {
	now := s.clk.Now()
	err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		q := sqlc.New(tx)
		r, err := getRow(ctx, q, id)
		if err != nil {
			return err
		}
		if r.Revision != revision {
			return ErrStale
		}
		p := sqlc.SetCampaignStatusParams{ID: id, StartedAt: r.StartedAt, ScannedUntil: r.ScannedUntil, SendAt: r.SendAt, At: millis(now), Actor: actor}
		switch {
		case action == ActionStart && (r.Status == StatusDraft || r.Status == StatusPaused):
			d, err := definitionOf(r)
			if err != nil {
				return fmt.Errorf("stored content: %w", err)
			}
			if err := d.Validate(); err != nil {
				return err
			}
			if err := checkSegment(ctx, tx, r.SegmentID); err != nil {
				return err
			}
			p.Status = StatusRunning
			if r.Status == StatusDraft {
				p.StartedAt, p.ScannedUntil = millis(now), millis(now)
				if r.Kind == KindOnce {
					if p.SendAt == 0 {
						p.SendAt = millis(now)
					}
					if p.SendAt+r.ExpirySeconds*1000 <= millis(now) {
						return ErrTooLate
					}
				}
			}
		case action == ActionPause && r.Status == StatusRunning:
			p.Status = StatusPaused
		case action == ActionEnd && r.Status != StatusEnded:
			p.Status = StatusEnded
			if err := q.CancelWaitingEntries(ctx, sqlc.CancelWaitingEntriesParams{CampaignID: id, Reason: ReasonEnded, At: millis(now)}); err != nil {
				return fmt.Errorf("cancel entries: %w", err)
			}
			if err := q.CancelCampaignMessages(ctx, sqlc.CancelCampaignMessagesParams{CampaignID: id, Reason: ReasonEnded, At: millis(now)}); err != nil {
				return fmt.Errorf("cancel messages: %w", err)
			}
		default:
			return ErrStatus
		}
		return q.SetCampaignStatus(ctx, p)
	})
	if err != nil {
		return fmt.Errorf("%s campaign: %w", action, err)
	}
	s.reloadAfterWrite(ctx)
	return nil
}

// Stop is the emergency stop of every campaign.
type Stop struct {
	On bool
	At time.Time
	By string
}

// Stopped reads the emergency stop.
func (s *Service) Stopped(ctx context.Context) (Stop, error) {
	r, err := s.store.Reading().GetCrmState(ctx)
	if err != nil {
		return Stop{}, fmt.Errorf("read emergency stop: %w", err)
	}
	return Stop{On: r.Stopped != 0, At: fromMillis(r.ChangedAt), By: r.ChangedBy}, nil
}

// SetStopped switches the emergency stop. Switching it on cancels, for good,
// every message that waits; while it is on nothing is decided or delivered.
func (s *Service) SetStopped(ctx context.Context, on bool, actor string) error {
	now := millis(s.clk.Now())
	err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		q := sqlc.New(tx)
		var v int64
		if on {
			v = 1
		}
		changed, err := q.SetCrmState(ctx, sqlc.SetCrmStateParams{Stopped: v, At: now, Actor: actor})
		if err != nil || changed == 0 || !on {
			return err
		}
		return q.CancelAllMessages(ctx, sqlc.CancelAllMessagesParams{Reason: ReasonStopped, At: now})
	})
	if err != nil {
		return fmt.Errorf("set emergency stop: %w", err)
	}
	s.reloadAfterWrite(ctx)
	return nil
}

// SegmentUsage names the campaigns that keep a segment from being deleted
// (segment.WithUsage). Ended ones do not.
func SegmentUsage(ctx context.Context, tx *sql.Tx, id int64) ([]string, error) {
	names, err := sqlc.New(tx).CampaignNamesUsingSegment(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("campaigns using segment: %w", err)
	}
	for i, n := range names {
		names[i] = "campaign “" + strings.TrimSpace(n) + "”"
	}
	return names, nil
}

// endIfFinished ends a one-off campaign once everything it had to do is over.
func (s *Service) endIfFinished(ctx context.Context, c sqlc.Campaign) error {
	if c.Kind != KindOnce || millis(s.clk.Now()) < c.SendAt+c.ExpirySeconds*1000 {
		return nil
	}
	return s.store.InTx(ctx, func(tx *sql.Tx) error {
		_, err := sqlc.New(tx).EndFinishedCampaign(ctx, sqlc.EndFinishedCampaignParams{ID: c.ID, At: millis(s.clk.Now())})
		return err
	})
}
