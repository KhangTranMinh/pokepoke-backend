package campaign

// Đọc chiến dịch từ DB, kèm số liệu cho danh sách của /admin.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// Numbers of one campaign, test messages left out. Waiting to Blocked count
// entries (people); the others count messages of one channel.
type Numbers struct {
	Waiting, Sent, Control, Blocked int64
	Shown, Clicked                  int64 // in-app
	Pushed, Opened, Dropped         int64 // push: accepted by FCM, opened, never sent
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
