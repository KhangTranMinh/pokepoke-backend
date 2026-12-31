package db

// Nhóm user (docs/design.md §13.8). Câu SELECT ra thành viên được ghép ở internal/feature/crm/segment từ các mảnh cố
// định, giá trị là tham số; ở đây chỉ bọc nó vào câu đếm / liệt kê và đọc bằng pool đọc.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// Actions of SegmentChange.
const (
	SegmentCreated = "create"
	SegmentUpdated = "update"
	SegmentDeleted = "delete"
)

// Segment is a stored segment; Definition is its JSON.
type Segment = sqlc.Segment

// SegmentChange is one line of the history of segments.
type SegmentChange = sqlc.SegmentHistory

// SegmentFilter is a condition over `users u`, built from fixed SQL pieces with
// one value of Args for every "?". Never put anything a person typed in Where.
type SegmentFilter struct {
	Where string
	Args  []any
}

// SegmentCounts is how many accounts match.
type SegmentCounts struct {
	Real, Demo int64
	Push       int64 // real accounts that can receive a push
}

// SegmentMember is an account of a segment.
type SegmentMember struct {
	ID, Email, DisplayName string
	Demo, Push             bool
}

// Segments lists the segments by name.
func (d *DB) Segments(ctx context.Context) ([]Segment, error) {
	rows, err := d.ReadQ.ListSegments(ctx)
	if err != nil {
		return nil, fmt.Errorf("list segments: %w", err)
	}
	return rows, nil
}

// Segment reads one segment; false = no such id.
func (d *DB) Segment(ctx context.Context, id int64) (Segment, bool, error) {
	row, err := d.ReadQ.GetSegment(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Segment{}, false, nil
	}
	if err != nil {
		return Segment{}, false, fmt.Errorf("get segment: %w", err)
	}
	return row, true, nil
}

// SegmentHistory returns the newest changes of segment id (0 = of all).
func (d *DB) SegmentHistory(ctx context.Context, id int64, limit int) ([]SegmentChange, error) {
	rows, err := d.ReadQ.ListSegmentHistory(ctx, sqlc.ListSegmentHistoryParams{SegmentID: id, RowLimit: int64(limit)})
	if err != nil {
		return nil, fmt.Errorf("list segment history: %w", err)
	}
	return rows, nil
}

// AppVersions lists the app versions of the installations of accounts.
func (d *DB) AppVersions(ctx context.Context, limit int) ([]string, error) {
	rows, err := d.ReadQ.ListAppVersions(ctx, int64(limit))
	if err != nil {
		return nil, fmt.Errorf("list app versions: %w", err)
	}
	return rows, nil
}

// CountSegment counts the accounts of f. push is the SQL (without parameters)
// that says whether an account can receive a push.
func (d *DB) CountSegment(ctx context.Context, f SegmentFilter, push string) (SegmentCounts, error) {
	var c SegmentCounts
	q := "SELECT COUNT(*) FILTER (WHERE u.demo = 0), COUNT(*) FILTER (WHERE u.demo <> 0), " + // fixed pieces only, see SegmentFilter
		"COUNT(*) FILTER (WHERE " + push + ") FROM users u WHERE " + f.Where
	if err := d.Read.QueryRowContext(ctx, q, f.Args...).Scan(&c.Real, &c.Demo, &c.Push); err != nil {
		return SegmentCounts{}, fmt.Errorf("count segment: %w", err)
	}
	return c, nil
}

// SegmentMembers returns at most limit accounts of f with an id above after,
// ordered by id.
func (d *DB) SegmentMembers(ctx context.Context, f SegmentFilter, push, after string, withDemo bool, limit int) ([]SegmentMember, error) {
	demoMax := 0
	if withDemo {
		demoMax = 1
	}
	q := "SELECT u.id, u.email, u.display_name, u.demo, " + push + //nolint:gosec // fixed pieces only, see SegmentFilter
		" FROM users u WHERE u.id > ? AND u.demo <= ? AND " + f.Where + " ORDER BY u.id LIMIT ?"
	args := append([]any{after, demoMax}, f.Args...)
	rows, err := d.Read.QueryContext(ctx, q, append(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("list segment members: %w", err)
	}
	defer func() { _ = rows.Close() }() // rows.Err reports failures
	var out []SegmentMember
	for rows.Next() {
		var m SegmentMember
		if err := rows.Scan(&m.ID, &m.Email, &m.DisplayName, &m.Demo, &m.Push); err != nil {
			return nil, fmt.Errorf("scan segment member: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list segment members: %w", err)
	}
	return out, nil
}

// InSegment reports whether the real account userID matches f.
func (d *DB) InSegment(ctx context.Context, f SegmentFilter, userID string) (bool, error) {
	q := "SELECT EXISTS(SELECT 1 FROM users u WHERE u.id = ? AND u.demo = 0 AND " + f.Where + ")" // fixed pieces only, see SegmentFilter
	var ok bool
	if err := d.Read.QueryRowContext(ctx, q, append([]any{userID}, f.Args...)...).Scan(&ok); err != nil {
		return false, fmt.Errorf("check segment member: %w", err)
	}
	return ok, nil
}

// SegmentTx is Segment as of tx.
func SegmentTx(ctx context.Context, tx *sql.Tx, id int64) (Segment, bool, error) {
	row, err := sqlc.New(tx).GetSegment(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Segment{}, false, nil
	}
	if err != nil {
		return Segment{}, false, fmt.Errorf("get segment: %w", err)
	}
	return row, true, nil
}

// SegmentNameTakenTx reports whether a segment other than id has this name.
func SegmentNameTakenTx(ctx context.Context, tx *sql.Tx, name string, id int64) (bool, error) {
	n, err := sqlc.New(tx).CountSegmentsNamed(ctx, sqlc.CountSegmentsNamedParams{Name: name, ID: id})
	if err != nil {
		return false, fmt.Errorf("check segment name: %w", err)
	}
	return n > 0, nil
}

// CountSegmentsTx counts the saved segments.
func CountSegmentsTx(ctx context.Context, tx *sql.Tx) (int64, error) {
	n, err := sqlc.New(tx).CountSegments(ctx)
	if err != nil {
		return 0, fmt.Errorf("count segments: %w", err)
	}
	return n, nil
}

// InsertSegmentTx stores a new segment and returns its id.
func InsertSegmentTx(ctx context.Context, tx *sql.Tx, name, definition, actor string, at int64) (int64, error) {
	id, err := sqlc.New(tx).InsertSegment(ctx, sqlc.InsertSegmentParams{Name: name, Definition: definition, At: at, Actor: actor})
	if err != nil {
		return 0, fmt.Errorf("insert segment: %w", err)
	}
	return id, nil
}

// UpdateSegmentTx changes a segment and raises its revision.
func UpdateSegmentTx(ctx context.Context, tx *sql.Tx, id int64, name, definition, actor string, at int64) error {
	if err := sqlc.New(tx).UpdateSegment(ctx, sqlc.UpdateSegmentParams{Name: name, Definition: definition, At: at, Actor: actor, ID: id}); err != nil {
		return fmt.Errorf("update segment: %w", err)
	}
	return nil
}

// DeleteSegmentTx removes a segment.
func DeleteSegmentTx(ctx context.Context, tx *sql.Tx, id int64) error {
	if err := sqlc.New(tx).DeleteSegment(ctx, id); err != nil {
		return fmt.Errorf("delete segment: %w", err)
	}
	return nil
}

// InsertSegmentHistoryTx records a change (ID is ignored).
func InsertSegmentHistoryTx(ctx context.Context, tx *sql.Tx, c SegmentChange) error {
	if err := sqlc.New(tx).InsertSegmentHistory(ctx, sqlc.InsertSegmentHistoryParams{
		SegmentID: c.SegmentID, Action: c.Action, OldName: c.OldName, OldValue: c.OldValue, NewName: c.NewName, NewValue: c.NewValue,
		ChangedAt: c.ChangedAt, ChangedBy: c.ChangedBy, RequestID: c.RequestID,
	}); err != nil {
		return fmt.Errorf("insert segment history: %w", err)
	}
	return nil
}
