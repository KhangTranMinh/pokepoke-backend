-- +goose Up
-- Push to single accounts (docs/api.md §21.4, plan.md §13.8). Times are epoch
-- millis, 0 = not yet. Older binaries ignore all of it.

-- One installation belongs to at most one user, a token to at most one
-- installation. The row goes with the session it was registered in, so every
-- way of ending a session removes it; a dead token is deleted.
CREATE TABLE device_tokens (
  installation_id TEXT PRIMARY KEY,
  user_id         TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  session_id      TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  token           TEXT NOT NULL UNIQUE,                         -- secret: never logged, never shown
  created_at      INTEGER NOT NULL,
  updated_at      INTEGER NOT NULL
);
CREATE INDEX device_tokens_user ON device_tokens(user_id);
CREATE INDEX device_tokens_session ON device_tokens(session_id);

-- The push row of campaign_messages (channel 'push'). clicked_at = opened
-- (push_opened), cancelled_at = never sent.
ALTER TABLE campaign_messages ADD COLUMN send_state TEXT NOT NULL DEFAULT '';   -- '' (in-app) | queued | sending | done
ALTER TABLE campaign_messages ADD COLUMN next_try_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE campaign_messages ADD COLUMN counted_at INTEGER NOT NULL DEFAULT 0;  -- counts for the frequency limits
ALTER TABLE campaign_messages ADD COLUMN sent_at INTEGER NOT NULL DEFAULT 0;     -- FCM accepted it for a device
ALTER TABLE campaign_messages ADD COLUMN push_error TEXT NOT NULL DEFAULT '';    -- '' | unknown | temporary | config
CREATE INDEX campaign_messages_push ON campaign_messages(next_try_at) WHERE send_state IN ('queued', 'sending');

-- What happened per device. A row is written before FCM is called, so a restart
-- in between never sends twice.
CREATE TABLE campaign_push_deliveries (
  message_id      TEXT NOT NULL REFERENCES campaign_messages(id) ON DELETE CASCADE,
  installation_id TEXT NOT NULL,
  state           TEXT NOT NULL CHECK (state IN ('sending', 'retry', 'sent', 'unknown', 'dead', 'gone')),
  attempts        INTEGER NOT NULL DEFAULT 0,
  next_try_at     INTEGER NOT NULL DEFAULT 0,
  updated_at      INTEGER NOT NULL,
  PRIMARY KEY (message_id, installation_id)
);

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
