-- +goose Up
-- Usage events (docs/api.md §15, docs/plan.md §13.8): what apps post to
-- /v1/events plus what the server records itself, in the transaction of the
-- action. Kept 90 days (daily cleanup). No emails, tokens or free text in
-- properties. Older binaries ignore the table.
CREATE TABLE events (
  id              TEXT PRIMARY KEY,                             -- UUID, made by the sender: a resend is a duplicate
  user_id         TEXT REFERENCES users(id) ON DELETE CASCADE,  -- NULL = not (yet) known
  installation_id TEXT,                                         -- NULL only for server events of requests without the header
  session_id      TEXT,                                         -- usage session (X-Session-Id), not a sign-in session
  seq             INTEGER,                                      -- client events: order within the session
  name            TEXT NOT NULL,                                -- declared in Go; no CHECK, later phases add values
  source          TEXT NOT NULL CHECK (source IN ('client', 'server')),
  properties      TEXT NOT NULL DEFAULT '{}',                   -- JSON object
  occurred_at     INTEGER NOT NULL,                             -- epoch millis, as the sender says
  received_at     INTEGER NOT NULL                              -- epoch millis, server clock
);
CREATE INDEX events_name ON events(name, occurred_at);
CREATE INDEX events_source ON events(source, occurred_at);
CREATE INDEX events_time ON events(occurred_at);
CREATE INDEX events_user ON events(user_id, occurred_at);
CREATE INDEX events_session ON events(session_id, installation_id);

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
