-- +goose Up
-- Reward shop (docs/api.md §18, docs/plan.md §13.2): the cards that can be
-- redeemed, the carts and the orders. A reward is never deleted (it is switched
-- off), so a collection keeps its cards. The images are files in
-- IMAGE_DIR/cards/, not part of the database: card_image is where they are
-- downloaded again from. Older binaries ignore these tables.
CREATE TABLE rewards (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  card_id    TEXT NOT NULL UNIQUE,                             -- TCGdex card id, e.g. base1-4
  card_set   TEXT NOT NULL,                                    -- name of the card's set, for the operator
  card_image TEXT NOT NULL,                                    -- TCGdex image URL without quality and extension
  image_file TEXT NOT NULL UNIQUE,                             -- file name in IMAGE_DIR/cards/
  name       TEXT NOT NULL,
  rarity     TEXT NOT NULL,                                    -- api.md §18; no CHECK, later values are possible
  price      INTEGER NOT NULL CHECK (price > 0),               -- credit
  stock      INTEGER NOT NULL CHECK (stock >= 0),              -- only ever changed by adding to it
  enabled    INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
  created_at INTEGER NOT NULL,                                 -- epoch millis
  updated_at INTEGER NOT NULL                                  -- epoch millis
);

CREATE TABLE cart_items (
  user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  reward_id INTEGER NOT NULL REFERENCES rewards(id),
  added_at  INTEGER NOT NULL,                                  -- epoch millis
  PRIMARY KEY (user_id, reward_id)
);

CREATE TABLE reward_orders (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id       TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  checkout_id   TEXT NOT NULL,                                 -- UUID of one checkout press
  total         INTEGER NOT NULL CHECK (total >= 0),           -- credit paid
  balance_after INTEGER NOT NULL CHECK (balance_after >= 0),   -- answered again when the checkout is repeated
  created_at    INTEGER NOT NULL,                              -- epoch millis
  UNIQUE (user_id, checkout_id)
);

CREATE TABLE reward_order_items (
  order_id  INTEGER NOT NULL REFERENCES reward_orders(id) ON DELETE CASCADE,
  user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  reward_id INTEGER NOT NULL REFERENCES rewards(id),
  price     INTEGER NOT NULL CHECK (price >= 0),               -- what was paid for this card
  PRIMARY KEY (order_id, reward_id),
  UNIQUE (user_id, reward_id)                                  -- one card of a kind per user
);

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
