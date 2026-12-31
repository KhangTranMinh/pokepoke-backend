package db

import (
	"context"
	"database/sql"
	"fmt"
)

// InTx runs fn in one write transaction: committed when fn returns nil, rolled
// back otherwise.
//
// The write pool has exactly ONE connection (docs/design.md §13.3): inside fn use
// only tx. Calling WriteQ, Write or InTx again waits for that connection
// forever. Do not call the network while the transaction is open.
func (d *DB) InTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := d.Write.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}
