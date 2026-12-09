-- +goose Up
CREATE TABLE push_sends (                     -- one row = one slot of one topic that was handled (even when sending failed)
  topic      TEXT NOT NULL,
  slot_at    INTEGER NOT NULL,                -- slot (epoch millis, 00:00 UTC + k × interval)
  pokemon_id INTEGER NOT NULL,
  status     TEXT NOT NULL CHECK (status IN ('pending','sent','failed')),
  message_id TEXT,                            -- name returned by FCM when sent
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (topic, slot_at)
);

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
