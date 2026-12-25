-- +goose Up
-- User segments (docs/plan.md §13.8, idea-crm.md §4). definition is versioned
-- JSON declared in Go (internal/feature/segment), checked when saved and again
-- when read. Older binaries ignore both tables and the index.
CREATE TABLE segments (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,                -- never reused: history and campaigns point at it
  name       TEXT NOT NULL UNIQUE COLLATE NOCASE,
  definition TEXT NOT NULL,                                    -- JSON
  revision   INTEGER NOT NULL DEFAULT 1,                       -- +1 per change; a stale edit is refused
  created_at INTEGER NOT NULL,                                 -- epoch millis
  created_by TEXT NOT NULL,                                    -- admin username
  updated_at INTEGER NOT NULL,                                 -- epoch millis
  updated_by TEXT NOT NULL
);

CREATE TABLE segment_history (                                 -- one row per change, outlives the segment
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  segment_id INTEGER NOT NULL,                                 -- no foreign key on purpose
  action     TEXT NOT NULL CHECK (action IN ('create', 'update', 'delete')),
  old_name   TEXT NOT NULL,                                    -- '' for create
  old_value  TEXT NOT NULL,                                    -- definition JSON, '' for create
  new_name   TEXT NOT NULL,                                    -- '' for delete
  new_value  TEXT NOT NULL,                                    -- '' for delete
  changed_at INTEGER NOT NULL,                                 -- epoch millis
  changed_by TEXT NOT NULL,
  request_id TEXT NOT NULL
);
CREATE INDEX segment_history_segment ON segment_history(segment_id, id);

-- "did X at least N times in D days" for one account: an exact seek.
CREATE INDEX events_user_name ON events(user_id, name, occurred_at);

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
