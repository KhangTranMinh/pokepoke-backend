-- +goose Up
-- CRM campaigns and in-app messages (docs/plan.md §13.8, idea-crm.md §5, §6).
-- Times are epoch millis, 0 = not yet. Older binaries ignore all of it.
CREATE TABLE campaigns (
  id             INTEGER PRIMARY KEY AUTOINCREMENT,             -- never reused: entries and events point at it
  name           TEXT NOT NULL UNIQUE COLLATE NOCASE,
  kind           TEXT NOT NULL CHECK (kind IN ('once', 'behaviour')),
  status         TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'running', 'paused', 'ended')),
  segment_id     INTEGER NOT NULL DEFAULT 0,                    -- 0 = everyone (behaviour only); no FK, see WithUsage
  send_at        INTEGER NOT NULL DEFAULT 0,                    -- once; 0 = when started
  trigger_event  TEXT NOT NULL DEFAULT '',                      -- behaviour: a journey step
  wait_seconds   INTEGER NOT NULL DEFAULT 0 CHECK (wait_seconds >= 0),
  goal_event     TEXT NOT NULL DEFAULT '',                      -- a journey step, '' = none
  category       TEXT NOT NULL CHECK (category IN ('promotion', 'service')),
  template       TEXT NOT NULL CHECK (template IN ('popup', 'banner')),
  content        TEXT NOT NULL,                                 -- JSON, checked in Go
  link           TEXT NOT NULL DEFAULT '',                      -- api.md §22, '' = the button only closes
  image_url      TEXT NOT NULL DEFAULT '',                      -- https, '' = none
  expiry_seconds INTEGER NOT NULL CHECK (expiry_seconds > 0),
  channel_inapp  INTEGER NOT NULL DEFAULT 1,
  channel_push   INTEGER NOT NULL DEFAULT 0,                    -- B42
  revision       INTEGER NOT NULL DEFAULT 1,                    -- +1 per change; a stale form is refused
  started_at     INTEGER NOT NULL DEFAULT 0,                    -- first start
  scanned_until  INTEGER NOT NULL DEFAULT 0,                    -- behaviour: events.received_at looked at so far
  member_cursor  TEXT NOT NULL DEFAULT '',                      -- once: last account enrolled
  enrolled_at    INTEGER NOT NULL DEFAULT 0,                    -- once: every member is enrolled
  created_at     INTEGER NOT NULL,
  created_by     TEXT NOT NULL,
  updated_at     INTEGER NOT NULL,
  updated_by     TEXT NOT NULL
);

-- One row per user and trigger occurrence: who was eligible and what was decided.
CREATE TABLE campaign_entries (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  campaign_id INTEGER NOT NULL REFERENCES campaigns(id) ON DELETE CASCADE,
  user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  occurrence  TEXT NOT NULL,                                    -- trigger event id, 'once', or 'test:<uuid>'
  occurred_at INTEGER NOT NULL,                                 -- the goal counts from here
  due_at      INTEGER NOT NULL,
  state       TEXT NOT NULL CHECK (state IN ('waiting', 'sent', 'control', 'blocked')),
  reason      TEXT NOT NULL DEFAULT '',                         -- of blocked
  test        INTEGER NOT NULL DEFAULT 0,                       -- "send a test": left out of every number
  decided_at  INTEGER NOT NULL DEFAULT 0,                       -- sent / control: conversion counts from here
  created_at  INTEGER NOT NULL,
  UNIQUE (campaign_id, user_id, occurrence)                     -- never twice
);
CREATE INDEX campaign_entries_due ON campaign_entries(campaign_id, due_at) WHERE state = 'waiting';
CREATE INDEX campaign_entries_state ON campaign_entries(campaign_id, state, reason);
CREATE INDEX campaign_entries_user ON campaign_entries(user_id);

-- One row per entry and channel. B42 adds the channel 'push' (and its columns).
CREATE TABLE campaign_messages (
  id            TEXT PRIMARY KEY,                               -- UUIDv7, the app's message id
  entry_id      INTEGER NOT NULL REFERENCES campaign_entries(id) ON DELETE CASCADE,
  campaign_id   INTEGER NOT NULL REFERENCES campaigns(id) ON DELETE CASCADE,
  user_id       TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  channel       TEXT NOT NULL,                                  -- 'inapp'
  test          INTEGER NOT NULL DEFAULT 0,
  created_at    INTEGER NOT NULL,
  expires_at    INTEGER NOT NULL,
  shown_at      INTEGER NOT NULL DEFAULT 0,
  clicked_at    INTEGER NOT NULL DEFAULT 0,
  dismissed_at  INTEGER NOT NULL DEFAULT 0,
  cancelled_at  INTEGER NOT NULL DEFAULT 0,                     -- never delivered
  cancel_reason TEXT NOT NULL DEFAULT '',
  UNIQUE (entry_id, channel)
);
-- Waiting = none of the four happened (and not expired).
CREATE INDEX campaign_messages_waiting ON campaign_messages(user_id, expires_at)
  WHERE shown_at = 0 AND clicked_at = 0 AND dismissed_at = 0 AND cancelled_at = 0;
CREATE INDEX campaign_messages_user ON campaign_messages(user_id, channel, created_at);
CREATE INDEX campaign_messages_campaign ON campaign_messages(campaign_id);
CREATE INDEX campaign_messages_entry ON campaign_messages(entry_id);

CREATE TABLE message_preferences (                              -- no row = promotions on
  user_id    TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  promotions INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE crm_state (                                        -- the emergency stop of every campaign
  id         INTEGER PRIMARY KEY CHECK (id = 1),
  stopped    INTEGER NOT NULL,
  changed_at INTEGER NOT NULL,
  changed_by TEXT NOT NULL
);
INSERT INTO crm_state (id, stopped, changed_at, changed_by) VALUES (1, 0, 0, '');

-- New trigger events in the order the server received them (late ones included).
CREATE INDEX events_name_received ON events(name, received_at, id);

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
