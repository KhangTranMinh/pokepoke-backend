-- +goose Up
-- App version gate, edited at /admin/app (docs/api.md §12). A platform without a
-- row has no minimum. Older binaries ignore both tables.
CREATE TABLE app_config (
  platform       TEXT PRIMARY KEY CHECK (platform IN ('android','ios')),
  min_version    TEXT NOT NULL,               -- MAJOR.MINOR.PATCH; 0.0.0 = nothing is refused
  latest_version TEXT,                        -- NULL = not announced
  update_url     TEXT,                        -- NULL = none; https only
  updated_at     INTEGER NOT NULL,            -- epoch millis
  updated_by     TEXT NOT NULL                -- admin username
);

CREATE TABLE app_config_history (             -- one row per change, never updated
  id                 INTEGER PRIMARY KEY AUTOINCREMENT,
  platform           TEXT NOT NULL CHECK (platform IN ('android','ios')),
  old_min_version    TEXT NOT NULL,
  old_latest_version TEXT,
  old_update_url     TEXT,
  new_min_version    TEXT NOT NULL,
  new_latest_version TEXT,
  new_update_url     TEXT,
  changed_at         INTEGER NOT NULL,        -- epoch millis
  changed_by         TEXT NOT NULL,
  request_id         TEXT NOT NULL
);

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
