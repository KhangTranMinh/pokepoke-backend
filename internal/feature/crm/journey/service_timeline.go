package journey

import (
	"context"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Cursor is a place in a timeline: the page after it holds older events.
type Cursor struct {
	At int64
	ID string
}

// Timeline is one page of the visits of an account, newest first.
type Timeline struct {
	Visits []Visit
	Older  *Cursor // nil = no older events in the range
}

// Timeline returns the events of userID in the filter's range that are older
// than before (nil = the newest). The platform filter applies per visit.
func (s *Service) Timeline(ctx context.Context, userID string, f Filter, before *Cursor) (Timeline, error) {
	since, until := f.Bounds()
	at, id := until-1, "\U0010FFFF"
	if before != nil && before.At < until {
		at, id = before.At, before.ID
	}
	rows, err := s.store.UserTimeline(ctx, userID, since, at, id, TimelineRows+1)
	if err != nil {
		return Timeline{}, err
	}
	var t Timeline
	if len(rows) > TimelineRows {
		rows = rows[:TimelineRows]
		last := rows[len(rows)-1]
		t.Older = &Cursor{At: last.OccurredAt, ID: last.ID}
	}
	t.Visits = buildVisits(rows, f.Platform)
	return t, nil
}

// Activity is the part of a user profile that journeys know.
type Activity struct {
	LastOpen time.Time // zero = no app_opened kept
	Devices  []db.UserDevice
}

// Activity reads the last app open and the devices of userID.
func (s *Service) Activity(ctx context.Context, userID string) (Activity, error) {
	at, err := s.store.LastUserEventAt(ctx, userID, events.AppOpened)
	if err != nil {
		return Activity{}, err
	}
	devices, err := s.store.UserDevices(ctx, userID)
	if err != nil {
		return Activity{}, err
	}
	a := Activity{Devices: devices}
	if at > 0 {
		a.LastOpen = time.UnixMilli(at)
	}
	return a, nil
}
