package segment

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Change is a segment to store.
type Change struct {
	ID         int64 // 0 = a new one
	Revision   int64 // of the segment the form was made from
	Name       string
	Definition Definition
	Actor      string
	RequestID  string
}

// Save creates or changes a segment and returns its id. Saving what is already
// stored writes nothing.
func (s *Service) Save(ctx context.Context, c Change) (int64, error) {
	if err := ValidName(c.Name); err != nil {
		return 0, fmt.Errorf("segment name: %w", err)
	}
	def, err := c.Definition.Encode()
	if err != nil {
		return 0, err
	}
	id, now := c.ID, s.clk.Now().UnixMilli()
	err = s.store.InTx(ctx, func(tx *sql.Tx) error {
		var old db.Segment
		if c.ID != 0 {
			var found bool
			if old, found, err = db.SegmentTx(ctx, tx, c.ID); err != nil {
				return err
			} else if !found {
				return ErrNotFound
			}
			if old.Revision != c.Revision {
				return ErrStale
			}
			if old.Name == c.Name && old.Definition == def {
				return nil
			}
		}
		if taken, err := db.SegmentNameTakenTx(ctx, tx, c.Name, c.ID); err != nil {
			return err
		} else if taken {
			return ErrNameTaken
		}
		h := db.SegmentChange{Action: db.SegmentUpdated, OldName: old.Name, OldValue: old.Definition, NewName: c.Name, NewValue: def,
			ChangedAt: now, ChangedBy: c.Actor, RequestID: c.RequestID}
		if c.ID == 0 {
			n, err := db.CountSegmentsTx(ctx, tx)
			if err != nil {
				return err
			}
			if n >= MaxSegments {
				return ErrTooMany
			}
			if id, err = db.InsertSegmentTx(ctx, tx, c.Name, def, c.Actor, now); err != nil {
				return err
			}
			h.Action = db.SegmentCreated
		} else if err := db.UpdateSegmentTx(ctx, tx, c.ID, c.Name, def, c.Actor, now); err != nil {
			return err
		}
		h.SegmentID = id
		return db.InsertSegmentHistoryTx(ctx, tx, h)
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}
