package db

// Tài khoản của /admin (ngoài tài khoản trong file env). Không liên quan bảng users của app.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// Staff is an account of /admin with its password hash.
type Staff = sqlc.AdminStaff

// StaffRow is an account as a page may show it.
type StaffRow = sqlc.ListStaffRow

// ListStaff lists the accounts by area and name.
func (d *DB) ListStaff(ctx context.Context) ([]StaffRow, error) {
	rows, err := d.ReadQ.ListStaff(ctx)
	if err != nil {
		return nil, fmt.Errorf("list staff: %w", err)
	}
	return rows, nil
}

// GetStaff reads one account; false when there is none.
func (d *DB) GetStaff(ctx context.Context, username string) (Staff, bool, error) {
	row, err := d.ReadQ.GetStaff(ctx, username)
	if errors.Is(err, sql.ErrNoRows) {
		return Staff{}, false, nil
	}
	if err != nil {
		return Staff{}, false, fmt.Errorf("get staff: %w", err)
	}
	return row, true, nil
}

// CreateStaff stores a new account; false when the name is taken.
func (d *DB) CreateStaff(ctx context.Context, s Staff) (bool, error) {
	n, err := d.WriteQ.InsertStaff(ctx, sqlc.InsertStaffParams(s))
	if err != nil {
		return false, fmt.Errorf("create staff: %w", err)
	}
	return n > 0, nil
}

// SetStaffPassword replaces a password hash; false when there is no such account.
func (d *DB) SetStaffPassword(ctx context.Context, username, hash string) (bool, error) {
	n, err := d.WriteQ.SetStaffPassword(ctx, sqlc.SetStaffPasswordParams{Username: username, PasswordHash: hash})
	if err != nil {
		return false, fmt.Errorf("set staff password: %w", err)
	}
	return n > 0, nil
}

// DeleteStaff removes an account; false when there is none.
func (d *DB) DeleteStaff(ctx context.Context, username string) (bool, error) {
	n, err := d.WriteQ.DeleteStaff(ctx, username)
	if err != nil {
		return false, fmt.Errorf("delete staff: %w", err)
	}
	return n > 0, nil
}
