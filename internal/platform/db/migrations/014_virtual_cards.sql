-- +goose Up
-- Virtual cards of the SIMULATED payment gateway (docs/plan.md §13.6,
-- docs/ideas-261225/idea-payments.md). No real card, bank or payment provider
-- is involved: the numbers (all starting with 9999), CVVs and the one-time code
-- below are made-up test data, public on purpose and shown on /admin/cards.
-- One row of virtual_card_entries per movement or attempt, so
-- balance = SUM(amount). Older binaries ignore both tables.
-- Every statement may run again without changing a card that exists.
CREATE TABLE IF NOT EXISTS virtual_cards (
  id              INTEGER PRIMARY KEY,
  number          TEXT NOT NULL UNIQUE CHECK (length(number) = 16 AND number LIKE '9999%'),
  holder          TEXT NOT NULL,
  expiry_month    INTEGER NOT NULL CHECK (expiry_month BETWEEN 1 AND 12),
  expiry_year     INTEGER NOT NULL,
  cvv             TEXT NOT NULL,
  otp             TEXT NOT NULL DEFAULT '',                     -- '' = never asks for a code
  behaviour       TEXT NOT NULL,                                -- payment.Behaviour
  initial_balance INTEGER NOT NULL CHECK (initial_balance >= 0),-- VND
  balance         INTEGER NOT NULL CHECK (balance >= 0),        -- VND
  updated_at      INTEGER NOT NULL                              -- epoch millis
);

CREATE TABLE IF NOT EXISTS virtual_card_entries (               -- never edited by the app
  id              INTEGER PRIMARY KEY AUTOINCREMENT,            -- order of the history and its cursor
  card_id         INTEGER NOT NULL REFERENCES virtual_cards(id),
  -- A deleted account leaves its lines, so the balance stays their sum.
  user_id         TEXT REFERENCES users(id) ON DELETE SET NULL,
  kind            TEXT NOT NULL CHECK (kind IN ('opening', 'charge', 'refund', 'top_up', 'reset')),
  status          TEXT NOT NULL CHECK (status IN ('succeeded', 'declined')),
  failure_code    TEXT NOT NULL DEFAULT '',                     -- api.md §19.2
  amount          INTEGER NOT NULL,                             -- VND; + into the card, - out of it
  requested       INTEGER NOT NULL DEFAULT 0,                   -- VND asked for by a charge
  balance_after   INTEGER NOT NULL CHECK (balance_after >= 0),
  order_ref       TEXT,                                         -- what was paid for; NULL = not a payment
  idempotency_key TEXT NOT NULL UNIQUE,
  product         TEXT NOT NULL DEFAULT '',                     -- product id, for the history
  renewal         INTEGER NOT NULL DEFAULT 0 CHECK (renewal IN (0, 1)),
  actor           TEXT NOT NULL DEFAULT '',                     -- admin username, '' = the app
  created_at      INTEGER NOT NULL,                             -- epoch millis
  CHECK (status = 'succeeded' OR amount = 0)                    -- a declined charge takes nothing
);
CREATE INDEX IF NOT EXISTS virtual_card_entries_card ON virtual_card_entries(card_id, id);
-- One order is paid at most once and refunded at most once, whatever the keys.
CREATE UNIQUE INDEX IF NOT EXISTS virtual_card_entries_order ON virtual_card_entries(order_ref, kind)
  WHERE status = 'succeeded' AND order_ref IS NOT NULL;

INSERT OR IGNORE INTO virtual_cards
  (id, number, holder, expiry_month, expiry_year, cvv, otp, behaviour, initial_balance, balance, updated_at)
VALUES
  (1, '9999000000000103', 'TEST SUCCESS',       12, 2040, '123', '',       'success',          100000000, 100000000, CAST(strftime('%s', 'now') AS INTEGER) * 1000),
  (2, '9999000000000202', 'TEST DECLINED',      12, 2040, '234', '',       'declined',           1000000,   1000000, CAST(strftime('%s', 'now') AS INTEGER) * 1000),
  (3, '9999000000000301', 'TEST NO FUNDS',      12, 2040, '345', '',       'success',                  0,         0, CAST(strftime('%s', 'now') AS INTEGER) * 1000),
  (4, '9999000000000400', 'TEST EXPIRED',        1, 2020, '456', '',       'expired',            1000000,   1000000, CAST(strftime('%s', 'now') AS INTEGER) * 1000),
  (5, '9999000000000509', 'TEST OTP',           12, 2040, '567', '246810', 'otp',                1000000,   1000000, CAST(strftime('%s', 'now') AS INTEGER) * 1000),
  (6, '9999000000000608', 'TEST SLOW',          12, 2040, '678', '',       'slow',               1000000,   1000000, CAST(strftime('%s', 'now') AS INTEGER) * 1000),
  (7, '9999000000000707', 'TEST RENEWAL FAILS', 12, 2040, '789', '',       'renewal_declined',   1000000,   1000000, CAST(strftime('%s', 'now') AS INTEGER) * 1000),
  (8, '9999000000000806', 'TEST ONE MONTH',     12, 2040, '890', '',       'success',             150000,    150000, CAST(strftime('%s', 'now') AS INTEGER) * 1000);

-- The opening line of each card: its initial balance.
INSERT OR IGNORE INTO virtual_card_entries (card_id, kind, status, amount, balance_after, idempotency_key, created_at)
SELECT id, 'opening', 'succeeded', initial_balance, initial_balance, 'opening:' || id, updated_at
FROM virtual_cards WHERE id BETWEEN 1 AND 8;

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
