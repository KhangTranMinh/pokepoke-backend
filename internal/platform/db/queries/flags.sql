-- Feature flags (docs/api.md s.13).

-- name: ListFeatureFlags :many
SELECT * FROM feature_flags ORDER BY key;

-- name: GetFeatureFlag :one
SELECT * FROM feature_flags WHERE key = ?;

-- name: UpsertFeatureFlag :exec
INSERT INTO feature_flags (key, enabled, android, ios, min_android_version, min_ios_version, percent, updated_at, updated_by)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (key) DO UPDATE SET
  enabled = excluded.enabled,
  android = excluded.android,
  ios = excluded.ios,
  min_android_version = excluded.min_android_version,
  min_ios_version = excluded.min_ios_version,
  percent = excluded.percent,
  updated_at = excluded.updated_at,
  updated_by = excluded.updated_by;

-- name: ListAllFeatureFlagUsers :many
SELECT key, user_id FROM feature_flag_users;

-- name: ListFeatureFlagUsers :many
SELECT u.id, u.email, u.display_name, f.added_at, f.added_by
FROM feature_flag_users f JOIN users u ON u.id = f.user_id
WHERE f.key = ? ORDER BY f.added_at DESC, u.id;

-- name: InsertFeatureFlagUser :execrows
INSERT INTO feature_flag_users (key, user_id, added_at, added_by) VALUES (?, ?, ?, ?)
ON CONFLICT (key, user_id) DO NOTHING;

-- name: DeleteFeatureFlagUser :execrows
DELETE FROM feature_flag_users WHERE key = ? AND user_id = ?;

-- name: InsertFeatureFlagHistory :exec
INSERT INTO feature_flag_history (key, action, old_value, new_value, user_id, changed_at, changed_by, request_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListFeatureFlagHistory :many
-- An empty key lists the changes of every flag.
SELECT h.id, h.key, h.action, h.old_value, h.new_value, h.changed_at, h.changed_by, h.request_id, u.email AS user_email
FROM feature_flag_history h LEFT JOIN users u ON u.id = h.user_id
WHERE (CAST(sqlc.arg(flag_key) AS TEXT) = '' OR h.key = CAST(sqlc.arg(flag_key) AS TEXT))
ORDER BY h.id DESC LIMIT sqlc.arg(row_limit);
