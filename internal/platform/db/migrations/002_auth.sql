-- +goose Up
CREATE TABLE users (
  id                TEXT PRIMARY KEY,                     -- UUID v7
  email             TEXT NOT NULL UNIQUE COLLATE NOCASE,  -- trimmed + lowercased by the service
  email_verified_at INTEGER,                              -- NULL = not verified (Phase 1: Google users are always verified)
  password_hash     TEXT,                                 -- NULL = no password (Phase 1: always NULL)
  display_name      TEXT NOT NULL,
  created_at        INTEGER NOT NULL                      -- epoch millis
);

CREATE TABLE user_identities (
  provider   TEXT NOT NULL,                               -- 'google'
  subject    TEXT NOT NULL,                               -- Google `sub`
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  email      TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (provider, subject)
);
CREATE INDEX user_identities_user ON user_identities(user_id);

CREATE TABLE sessions (
  id           TEXT PRIMARY KEY,
  user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  token_hash   BLOB NOT NULL UNIQUE,                      -- SHA-256(token); the token itself is never stored
  device_name  TEXT,                                      -- X-Device-Name sent by the client
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER NOT NULL,
  expires_at   INTEGER NOT NULL
);
CREATE INDEX sessions_user ON sessions(user_id);
CREATE INDEX sessions_expires ON sessions(expires_at);

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
