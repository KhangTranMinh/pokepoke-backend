package campaign

// Tạo và sửa chiến dịch.

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/segment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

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
				Content: content, Link: d.Link, ImageUrl: d.ImageURL, ExpirySeconds: int64(d.Expiry / time.Second), ChannelInapp: boolToInt(d.InApp), ChannelPush: boolToInt(d.Push), At: now, Actor: c.Actor,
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
			Content: content, Link: d.Link, ImageUrl: d.ImageURL, ExpirySeconds: int64(d.Expiry / time.Second), ChannelInapp: boolToInt(d.InApp), ChannelPush: boolToInt(d.Push), At: now, Actor: c.Actor,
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
