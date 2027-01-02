package segment

import (
	"context"
	"database/sql"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// InUseError refuses to delete a segment that something uses.
type InUseError struct{ By []string }

func (e InUseError) Error() string { return "segment: used by " + strings.Join(e.By, ", ") }

// UsedBy lists what uses segment id; empty = it can be deleted.
func (s *Service) UsedBy(ctx context.Context, id int64) ([]string, error) {
	if s.usedBy == nil {
		return nil, nil
	}
	var by []string
	err := s.store.InTx(ctx, func(tx *sql.Tx) (err error) {
		by, err = s.usedBy(ctx, tx, id)
		return err
	})
	return by, err
}

// Delete removes a segment, unless something uses it (InUseError).
func (s *Service) Delete(ctx context.Context, id, revision int64, actor, requestID string) error {
	return s.store.InTx(ctx, func(tx *sql.Tx) error {
		old, found, err := db.SegmentTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if !found {
			return ErrNotFound
		}
		if old.Revision != revision {
			return ErrStale
		}
		if s.usedBy != nil {
			by, err := s.usedBy(ctx, tx, id)
			if err != nil {
				return err
			}
			if len(by) > 0 {
				return InUseError{By: by}
			}
		}
		if err := db.DeleteSegmentTx(ctx, tx, id); err != nil {
			return err
		}
		return db.InsertSegmentHistoryTx(ctx, tx, db.SegmentChange{SegmentID: id, Action: db.SegmentDeleted,
			OldName: old.Name, OldValue: old.Definition, ChangedAt: s.clk.Now().UnixMilli(), ChangedBy: actor, RequestID: requestID})
	})
}
