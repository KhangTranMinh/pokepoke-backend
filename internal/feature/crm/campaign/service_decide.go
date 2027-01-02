package campaign

// Một dòng đến hạn → 'sent' (kèm tin), 'control' hoặc 'blocked' (kèm lý do). Mọi điều kiện kiểm lại ngay lúc này,
// trong MỘT transaction ngắn; UPDATE có điều kiện state = 'waiting' nên hai lượt chạy song song chỉ một lượt thắng.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"

	"github.com/google/uuid"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/segment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// controlPercent of the eligible users never get a promotion.
const controlPercent = 10

// InControl reports whether userID is in the control group of a campaign. It
// never changes.
func InControl(campaignID int64, userID string) bool {
	sum := sha256.Sum256([]byte(strconv.FormatInt(campaignID, 10) + ":" + userID))
	return binary.BigEndian.Uint32(sum[:4])%100 < controlPercent
}

// audience is the segment of a campaign as read for this pass. broken: nobody
// can be asked about, so nothing is sent.
type audience struct {
	def    *segment.Definition // nil = everyone
	broken error
}

func (s *Service) audienceOf(ctx context.Context, c sqlc.Campaign) audience {
	if c.SegmentID == 0 {
		return audience{}
	}
	seg, err := s.segments.Get(ctx, c.SegmentID)
	if err == nil {
		err = seg.Err
	}
	if err != nil {
		return audience{broken: fmt.Errorf("segment %d: %w", c.SegmentID, err)}
	}
	return audience{def: &seg.Definition}
}

// didSince reports whether userID did the step at or after since.
func didSince(ctx context.Context, q *sqlc.Queries, userID, step string, since int64) (bool, error) {
	name, key, detail := journey.StepEvent(step)
	n, err := q.HasUserEvent(ctx, sqlc.HasUserEventParams{UserID: sql.NullString{String: userID, Valid: true},
		Name: name, Since: since, DetailKey: key, Detail: detail})
	if err != nil {
		return false, fmt.Errorf("check event: %w", err)
	}
	return n, nil
}

// decide settles one due entry. It leaves it waiting when the campaign is not
// running, everything is stopped, or the segment can not be read.
func (s *Service) decide(ctx context.Context, c sqlc.Campaign, a audience, e sqlc.CampaignEntry) error {
	now := millis(s.clk.Now())
	expires := e.DueAt + c.ExpirySeconds*1000
	member := true
	if expires > now && a.def != nil {
		var err error
		if member, err = s.segments.IsMember(ctx, *a.def, e.UserID); err != nil {
			return fmt.Errorf("segment member: %w", err)
		}
	}
	sent := false
	err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		q := sqlc.New(tx)
		state, err := q.GetCrmState(ctx)
		if err != nil || state.Stopped != 0 {
			return err
		}
		cur, err := getRow(ctx, q, c.ID)
		if err != nil || cur.Status != StatusRunning {
			return err
		}
		verdict, reason, err := s.verdict(ctx, q, cur, a, e, member, now)
		if err != nil || verdict == StateWaiting {
			return err
		}
		n, err := q.DecideEntry(ctx, sqlc.DecideEntryParams{ID: e.ID, State: verdict, Reason: reason, At: now})
		if err != nil || n == 0 || verdict != StateSent {
			return err
		}
		sent = true
		return insertMessages(ctx, q, cur.ChannelInapp != 0, cur.ChannelPush != 0, newMessage{e.ID, c.ID, e.UserID, false, now, expires})
	})
	if err != nil {
		return fmt.Errorf("decide entry %d: %w", e.ID, err)
	}
	if sent {
		s.refresh(ctx, e.UserID)
	}
	return nil
}

func (s *Service) verdict(ctx context.Context, q *sqlc.Queries, c sqlc.Campaign, a audience, e sqlc.CampaignEntry, member bool, now int64) (string, string, error) {
	block := func(reason string) (string, string, error) { return StateBlocked, reason, nil }
	if e.DueAt+c.ExpirySeconds*1000 <= now {
		return block(ReasonExpired)
	}
	u, err := q.GetCampaignUser(ctx, e.UserID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && u.Demo != 0 {
		return block(ReasonUser)
	}
	if err != nil {
		return "", "", fmt.Errorf("campaign user: %w", err)
	}
	if a.broken != nil {
		return StateWaiting, "", nil
	}
	if !member {
		return block(ReasonSegment)
	}
	if c.GoalEvent != "" {
		if done, err := didSince(ctx, q, e.UserID, c.GoalEvent, e.OccurredAt); err != nil {
			return "", "", err
		} else if done {
			return block(ReasonGoal)
		}
	}
	if c.Category == CategoryPromotion && u.Promotions == 0 {
		return block(ReasonPreference)
	}
	if c.Kind == KindBehaviour {
		if again, err := didSince(ctx, q, e.UserID, c.TriggerEvent, e.OccurredAt+1); err != nil {
			return "", "", err
		} else if again {
			return block(ReasonSuperseded)
		}
	}
	// Push only and nowhere to push: not eligible (before the control group, so
	// that both groups are reachable).
	if c.ChannelInapp == 0 {
		devices, err := q.ListPushDevices(ctx, sqlc.ListPushDevicesParams{UserID: e.UserID, Now: now})
		if err != nil {
			return "", "", fmt.Errorf("list devices: %w", err)
		}
		if len(devices) == 0 {
			return block(ReasonNoDevice)
		}
	}
	waiting, err := q.CountWaitingMessages(ctx, sqlc.CountWaitingMessagesParams{UserID: e.UserID, CampaignID: c.ID, Now: now})
	if err != nil {
		return "", "", fmt.Errorf("count waiting messages: %w", err)
	}
	if waiting > 0 {
		return block(ReasonAlreadyWaiting)
	}
	// Test accounts are never held back: the operator has to see the message.
	if c.Category == CategoryPromotion && !u.TestAccount && InControl(c.ID, e.UserID) {
		return StateControl, "", nil
	}
	return StateSent, "", nil
}

// newMessage is what the channels of one entry share.
type newMessage struct {
	entryID, campaignID int64
	userID              string
	test                bool
	now, expires        int64
}

// insertMessages makes one row per channel; a push one waits for the push job.
func insertMessages(ctx context.Context, q *sqlc.Queries, inApp, push bool, m newMessage) error {
	for _, ch := range []struct {
		name, state string
		wanted      bool
	}{{channelInApp, "", inApp}, {channelPush, sendQueued, push}} {
		if !ch.wanted {
			continue
		}
		id, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("generate message id: %w", err)
		}
		next := int64(0)
		if ch.state != "" {
			next = m.now
		}
		if err := q.InsertMessage(ctx, sqlc.InsertMessageParams{ID: id.String(), EntryID: m.entryID, CampaignID: m.campaignID, UserID: m.userID,
			Channel: ch.name, Test: boolToInt(m.test), CreatedAt: m.now, ExpiresAt: m.expires, SendState: ch.state, NextTryAt: next}); err != nil {
			return fmt.Errorf("insert %s message: %w", ch.name, err)
		}
	}
	return nil
}
