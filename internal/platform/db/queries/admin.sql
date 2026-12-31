-- Read-only queries for the /admin dashboard (docs/design.md s.8b).

-- name: CountImagesByStatus :many
SELECT image_status, COUNT(*) AS n FROM pokemon WHERE position >= 0 GROUP BY image_status;

-- name: CountInstallationsSince :one
SELECT COUNT(*) FROM client_installations WHERE last_seen_at >= ? AND demo = 0;

-- name: InstallationBreakdown :many
-- Active installations per platform x flavor x version over three windows.
SELECT platform, flavor, app_version,
  CAST(SUM(CASE WHEN last_seen_at >= sqlc.arg(since_1d) THEN 1 ELSE 0 END) AS INTEGER) AS active_1d,
  CAST(SUM(CASE WHEN last_seen_at >= sqlc.arg(since_7d) THEN 1 ELSE 0 END) AS INTEGER) AS active_7d,
  COUNT(*) AS active_30d
FROM client_installations
WHERE last_seen_at >= sqlc.arg(since_30d) AND demo = 0
GROUP BY platform, flavor, app_version
ORDER BY platform, flavor, app_version DESC;

-- name: ListInstallations :many
SELECT installation_id, platform, flavor, app_version, build_number, os_version,
  device_model, locale, push_enabled, user_id IS NOT NULL AS signed_in, first_seen_at, last_seen_at
FROM client_installations
WHERE demo = 0 AND (CAST(sqlc.arg(platform) AS TEXT) = '' OR platform = CAST(sqlc.arg(platform) AS TEXT))
  AND (CAST(sqlc.arg(flavor) AS TEXT) = '' OR flavor = CAST(sqlc.arg(flavor) AS TEXT))
ORDER BY last_seen_at DESC, installation_id
LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_offset);

-- name: CountInstallationsFiltered :one
SELECT COUNT(*) FROM client_installations
WHERE demo = 0 AND (CAST(sqlc.arg(platform) AS TEXT) = '' OR platform = CAST(sqlc.arg(platform) AS TEXT))
  AND (CAST(sqlc.arg(flavor) AS TEXT) = '' OR flavor = CAST(sqlc.arg(flavor) AS TEXT));

-- name: ListPushSends :many
SELECT s.topic, s.slot_at, s.pokemon_id, COALESCE(p.name, '') AS pokemon_name,
  s.status, COALESCE(s.message_id, '') AS message_id, s.updated_at
FROM push_sends s LEFT JOIN pokemon p ON p.id = s.pokemon_id
WHERE (CAST(sqlc.arg(topic) AS TEXT) = '' OR s.topic = CAST(sqlc.arg(topic) AS TEXT))
  AND (CAST(sqlc.arg(status) AS TEXT) = '' OR s.status = CAST(sqlc.arg(status) AS TEXT))
ORDER BY s.slot_at DESC, s.topic
LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_offset);

-- name: CountPushSendsFiltered :one
SELECT COUNT(*) FROM push_sends
WHERE (CAST(sqlc.arg(topic) AS TEXT) = '' OR topic = CAST(sqlc.arg(topic) AS TEXT))
  AND (CAST(sqlc.arg(status) AS TEXT) = '' OR status = CAST(sqlc.arg(status) AS TEXT));

-- name: CountPushSendsByStatusSince :many
SELECT status, COUNT(*) AS n FROM push_sends WHERE slot_at >= ? GROUP BY status;

-- name: LastPushSendPerTopic :many
-- The newest slot of every topic (its result for the push page).
SELECT s.topic, s.slot_at, s.status
FROM push_sends s
WHERE s.slot_at = (SELECT MAX(slot_at) FROM push_sends WHERE topic = s.topic);

-- name: AdminUserCounts :one
-- Accounts that exist now, and how many of them were created in three windows.
SELECT COUNT(*) AS total,
  CAST(COALESCE(SUM(CASE WHEN created_at >= sqlc.arg(since_1d) THEN 1 ELSE 0 END), 0) AS INTEGER) AS new_1d,
  CAST(COALESCE(SUM(CASE WHEN created_at >= sqlc.arg(since_7d) THEN 1 ELSE 0 END), 0) AS INTEGER) AS new_7d,
  CAST(COALESCE(SUM(CASE WHEN created_at >= sqlc.arg(since_30d) THEN 1 ELSE 0 END), 0) AS INTEGER) AS new_30d
FROM users WHERE demo = 0;

-- name: AdminFavouriteCounts :one
SELECT COUNT(*) AS favourites, COUNT(DISTINCT user_id) AS users FROM favourites;

-- name: AdminSessionCounts :one
SELECT COUNT(*) AS sessions, COUNT(DISTINCT user_id) AS users FROM sessions WHERE expires_at > ?;

-- name: TopFavourites :many
SELECT p.id, p.name, COUNT(*) AS n
FROM favourites f JOIN pokemon p ON p.id = f.pokemon_id
GROUP BY p.id, p.name
ORDER BY n DESC, p.id
LIMIT ?;

-- name: UsersCreatedPerDay :many
-- day = days since 1970-01-01 (UTC).
SELECT CAST(created_at / 86400000 AS INTEGER) AS day, COUNT(*) AS n
FROM users WHERE created_at >= ? AND demo = 0 GROUP BY 1;

-- name: InstallationsFirstSeenPerDay :many
SELECT CAST(first_seen_at / 86400000 AS INTEGER) AS day, COUNT(*) AS n
FROM client_installations WHERE first_seen_at >= ? AND demo = 0 GROUP BY 1;
