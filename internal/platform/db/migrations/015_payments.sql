-- +goose Up
-- Payments of the SIMULATED gateway (docs/api.md §19.2, docs/plan.md §13.2,
-- §13.6). No real money: only the virtual cards of migration 014. No card
-- number, CVV or code is ever stored here, and of the payment page's link only
-- a SHA-256. Older binaries ignore both tables.
CREATE TABLE payments (
  id              TEXT PRIMARY KEY,                             -- UUIDv7
  user_id         TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  request_id      TEXT NOT NULL,                                -- UUID of one press of "buy"
  kind            TEXT NOT NULL,                                -- 'topup'; later kinds are possible, no CHECK
  product_id      TEXT NOT NULL,
  amount_vnd      INTEGER NOT NULL CHECK (amount_vnd > 0),      -- price and credits as they were at creation
  credits         INTEGER NOT NULL DEFAULT 0 CHECK (credits >= 0),
  status          TEXT NOT NULL CHECK (status IN ('pending', 'processing', 'succeeded', 'canceled', 'expired')),
  failure_code    TEXT NOT NULL DEFAULT '',                     -- of the last declined charge (api.md §19.2)
  notice          TEXT NOT NULL DEFAULT '',                     -- why the page refused the last form, '' = none
  failures        INTEGER NOT NULL DEFAULT 0,                   -- wrong tries; also numbers the next charge attempt
  token_hash      TEXT NOT NULL UNIQUE,                         -- SHA-256 (hex) of the code of /pay/{code}
  card_id         INTEGER REFERENCES virtual_cards(id),         -- while waiting for the code, processing and after
  card_last4      TEXT NOT NULL DEFAULT '',
  submitted_at    INTEGER NOT NULL DEFAULT 0,                   -- epoch millis; of a slow charge
  ready_at        INTEGER NOT NULL DEFAULT 0,                   -- epoch millis; when to ask again
  charge_key      TEXT NOT NULL DEFAULT '',                     -- gateway key of the slow charge
  installation_id TEXT NOT NULL DEFAULT '',                     -- of the app that created it, for the server events
  session_id      TEXT NOT NULL DEFAULT '',
  created_at      INTEGER NOT NULL,                             -- epoch millis
  expires_at      INTEGER NOT NULL,                             -- epoch millis
  updated_at      INTEGER NOT NULL,                             -- epoch millis
  UNIQUE (user_id, request_id)
);
CREATE INDEX payments_open ON payments(status, ready_at) WHERE status IN ('pending', 'processing');

-- One row per charge or refund, failed ones included (api.md §19.4). Never
-- edited. It outlives the account (user_id becomes NULL), like the card's history.
CREATE TABLE payment_transactions (
  seq          INTEGER PRIMARY KEY AUTOINCREMENT,               -- order of the history and its cursor
  id           TEXT NOT NULL UNIQUE,                            -- UUIDv7, shown to the app
  user_id      TEXT REFERENCES users(id) ON DELETE SET NULL,
  kind         TEXT NOT NULL,                                   -- topup, subscription_purchase, subscription_renewal, refund
  product_id   TEXT NOT NULL,
  amount_vnd   INTEGER NOT NULL,                                -- negative for a refund
  status       TEXT NOT NULL CHECK (status IN ('succeeded', 'failed')),
  failure_code TEXT NOT NULL DEFAULT '',
  card_id      INTEGER NOT NULL REFERENCES virtual_cards(id),
  card_last4   TEXT NOT NULL,
  credits      INTEGER,                                         -- NULL = not a top up
  period_start INTEGER,                                         -- subscriptions only, epoch millis
  period_end   INTEGER,
  order_ref    TEXT NOT NULL,                                   -- gateway order, e.g. payment:<id>
  created_at   INTEGER NOT NULL                                 -- epoch millis
);
CREATE INDEX payment_transactions_user ON payment_transactions(user_id, seq);
-- One order succeeds at most once and is refunded at most once.
CREATE UNIQUE INDEX payment_transactions_order ON payment_transactions(order_ref, kind) WHERE status = 'succeeded';

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
