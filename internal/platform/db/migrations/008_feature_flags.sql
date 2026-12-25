-- +goose Up
-- Feature flags, edited at /admin/features (docs/api.md §13). A key without a
-- row is off. The keys are declared in Go: rows of unknown keys are ignored.
-- Older binaries ignore all three tables.
CREATE TABLE feature_flags (
  key                 TEXT PRIMARY KEY,
  enabled             INTEGER NOT NULL CHECK (enabled IN (0,1)),   -- master switch
  android             INTEGER NOT NULL CHECK (android IN (0,1)),
  ios                 INTEGER NOT NULL CHECK (ios IN (0,1)),
  min_android_version TEXT NOT NULL,                               -- MAJOR.MINOR.PATCH; 0.0.0 = any
  min_ios_version     TEXT NOT NULL,
  percent             INTEGER NOT NULL CHECK (percent BETWEEN 0 AND 100),
  updated_at          INTEGER NOT NULL,                            -- epoch millis
  updated_by          TEXT NOT NULL                                -- admin username
);

-- Users who get a feature whatever the rollout percentage is. No foreign key on
-- key: a user can be listed before the flag was ever saved.
CREATE TABLE feature_flag_users (
  key      TEXT NOT NULL,
  user_id  TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  added_at INTEGER NOT NULL,
  added_by TEXT NOT NULL,
  PRIMARY KEY (key, user_id)
);
CREATE INDEX feature_flag_users_user ON feature_flag_users(user_id);

CREATE TABLE feature_flag_history (             -- one row per change, never updated by the app
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  key        TEXT NOT NULL,
  action     TEXT NOT NULL CHECK (action IN ('update','add_user','remove_user')),
  old_value  TEXT NOT NULL,                     -- readable settings; '' for user actions
  new_value  TEXT NOT NULL,
  user_id    TEXT REFERENCES users(id) ON DELETE SET NULL,  -- user actions; NULL once the account is deleted
  changed_at INTEGER NOT NULL,                  -- epoch millis
  changed_by TEXT NOT NULL,
  request_id TEXT NOT NULL
);
CREATE INDEX feature_flag_history_key ON feature_flag_history(key, id);
CREATE INDEX feature_flag_history_user ON feature_flag_history(user_id);

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
