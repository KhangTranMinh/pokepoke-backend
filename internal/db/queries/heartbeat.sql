-- name: UpsertInstallation :exec
INSERT INTO client_installations (
  installation_id, platform, flavor, app_version, build_number, os_version,
  device_model, locale, push_enabled, user_id, first_seen_at, last_seen_at
) VALUES (
  ?, ?, ?, ?, ?, ?, ?, ?, ?,
  -- A still-valid access token may name a deleted user: store NULL then, not a foreign key error.
  (SELECT u.id FROM users u WHERE u.id = sqlc.narg(user_id)),
  sqlc.arg(first_seen_at), sqlc.arg(last_seen_at)
)
ON CONFLICT (installation_id) DO UPDATE SET
  platform     = excluded.platform,
  flavor       = excluded.flavor,
  app_version  = excluded.app_version,
  build_number = excluded.build_number,
  os_version   = excluded.os_version,
  device_model = excluded.device_model,
  locale       = excluded.locale,
  push_enabled = excluded.push_enabled,
  user_id      = excluded.user_id,
  last_seen_at = excluded.last_seen_at;

-- name: DeleteInstallationsSeenBefore :execrows
DELETE FROM client_installations WHERE last_seen_at < ?;
