-- +goose Up
-- Credit ledger (docs/api.md §14, docs/plan.md §13.3). One account per user,
-- created at the first use with the welcome gift; every change of the balance
-- is one row of credit_entries, so balance = SUM(amount). Older binaries ignore
-- both tables.
CREATE TABLE credit_accounts (
  user_id    TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  balance    INTEGER NOT NULL CHECK (balance >= 0),
  updated_at INTEGER NOT NULL                                   -- epoch millis
);

CREATE TABLE credit_entries (                                   -- never updated by the app
  id              INTEGER PRIMARY KEY AUTOINCREMENT,            -- order of the history and its cursor
  user_id         TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  amount          INTEGER NOT NULL CHECK (amount <> 0),         -- + added, - spent
  balance_after   INTEGER NOT NULL CHECK (balance_after >= 0),
  reason          TEXT NOT NULL,                                -- api.md §14.2; no CHECK, later phases add values
  idempotency_key TEXT NOT NULL,                                -- welcome, admin:<nonce>, quiz:<id>...
  note            TEXT NOT NULL DEFAULT '',                     -- admin adjustments only, never sent to apps
  actor           TEXT NOT NULL DEFAULT '',                     -- admin username, '' = the app
  created_at      INTEGER NOT NULL,                             -- epoch millis
  UNIQUE (user_id, idempotency_key)
);
CREATE INDEX credit_entries_user ON credit_entries(user_id, id);

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
