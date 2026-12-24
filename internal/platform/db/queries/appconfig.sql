-- App version gate (docs/api.md s.12).

-- name: ListAppConfig :many
SELECT * FROM app_config ORDER BY platform;

-- name: GetAppConfig :one
SELECT * FROM app_config WHERE platform = ?;

-- name: UpsertAppConfig :exec
INSERT INTO app_config (platform, min_version, latest_version, update_url, updated_at, updated_by)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (platform) DO UPDATE SET
  min_version = excluded.min_version,
  latest_version = excluded.latest_version,
  update_url = excluded.update_url,
  updated_at = excluded.updated_at,
  updated_by = excluded.updated_by;

-- name: InsertAppConfigHistory :exec
INSERT INTO app_config_history (platform, old_min_version, old_latest_version, old_update_url,
  new_min_version, new_latest_version, new_update_url, changed_at, changed_by, request_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListAppConfigHistory :many
SELECT * FROM app_config_history ORDER BY id DESC LIMIT ?;
