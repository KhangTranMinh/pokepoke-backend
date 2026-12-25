-- +goose Up
-- Subscriptions of the SIMULATED payment (docs/api.md §19.3, docs/plan.md
-- §13.7). Everything here goes away with the account; the money history is
-- payment_transactions (migration 015). Older binaries ignore these tables.
CREATE TABLE subscriptions (
  user_id       TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE, -- one plan per account
  id            TEXT NOT NULL UNIQUE,                -- UUIDv7 of this run of a plan, new at each start
  plan_id       TEXT NOT NULL,                       -- of the running period
  next_plan_id  TEXT NOT NULL DEFAULT '',            -- from the next period on, '' = the same
  status        TEXT NOT NULL CHECK (status IN ('active', 'canceled', 'past_due', 'expired')),
  anchor_at     INTEGER NOT NULL,                    -- epoch millis; period edges are anchor + n months or years
  anchor_index  INTEGER NOT NULL DEFAULT 0,          -- n of the start of the running period
  period_no     INTEGER NOT NULL,                    -- counts the paid periods, never goes back
  period_start  INTEGER NOT NULL,                    -- epoch millis
  period_end    INTEGER NOT NULL,                    -- epoch millis
  grace_ends_at INTEGER NOT NULL DEFAULT 0,          -- epoch millis, of past_due
  due_at        INTEGER NOT NULL,                    -- epoch millis; when the job looks at it next
  attempts      INTEGER NOT NULL DEFAULT 0,          -- declined charges of the next period; numbers the keys
  renewals      INTEGER NOT NULL DEFAULT 0,          -- paid renewals, of the limit of a test account
  test_mode     INTEGER NOT NULL DEFAULT 0,          -- the running period is a short one
  card_id       INTEGER NOT NULL REFERENCES virtual_cards(id),
  card_last4    TEXT NOT NULL,
  order_ref     TEXT NOT NULL,                       -- gateway order of the running period
  created_at    INTEGER NOT NULL,                    -- epoch millis
  updated_at    INTEGER NOT NULL                     -- epoch millis
);
CREATE INDEX subscriptions_due ON subscriptions(due_at) WHERE status != 'expired';

-- One row per paid period: a period of a plan is paid once.
CREATE TABLE subscription_periods (
  user_id         TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  subscription_id TEXT NOT NULL,
  period_no       INTEGER NOT NULL,
  plan_id         TEXT NOT NULL,
  starts_at       INTEGER NOT NULL,                  -- epoch millis
  ends_at         INTEGER NOT NULL,                  -- epoch millis
  test_mode       INTEGER NOT NULL,
  order_ref       TEXT NOT NULL UNIQUE,
  created_at      INTEGER NOT NULL,                  -- epoch millis
  PRIMARY KEY (subscription_id, period_no)
);
CREATE INDEX subscription_periods_user ON subscription_periods(user_id, created_at);

-- Accounts whose plans have short periods, marked on /admin/subscriptions.
CREATE TABLE test_accounts (
  user_id    TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  marked_by  TEXT NOT NULL,
  created_at INTEGER NOT NULL                        -- epoch millis
);

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
