-- FCM tokens of single accounts (docs/api.md s.21.4). Never select a token for a
-- page or a log.

-- name: LiveSession :one
SELECT COUNT(*) FROM sessions WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id) AND expires_at > sqlc.arg(now);

-- name: DropTokenElsewhere :exec
DELETE FROM device_tokens WHERE token = sqlc.arg(token) AND installation_id <> sqlc.arg(installation_id);

-- name: UpsertDeviceToken :exec
INSERT INTO device_tokens (installation_id, user_id, session_id, token, created_at, updated_at)
VALUES (sqlc.arg(installation_id), sqlc.arg(user_id), sqlc.arg(session_id), sqlc.arg(token), sqlc.arg(at), sqlc.arg(at))
ON CONFLICT (installation_id) DO UPDATE SET user_id = excluded.user_id, session_id = excluded.session_id,
  token = excluded.token, updated_at = excluded.updated_at;

-- name: TrimDeviceTokens :exec
-- Keeps the newest ones of one account.
DELETE FROM device_tokens WHERE device_tokens.user_id = sqlc.arg(user_id) AND device_tokens.installation_id NOT IN (
  SELECT k.installation_id FROM device_tokens k WHERE k.user_id = sqlc.arg(user_id)
  ORDER BY k.updated_at DESC, k.installation_id LIMIT sqlc.arg(keep));

-- name: DeleteDeviceToken :exec
DELETE FROM device_tokens WHERE installation_id = sqlc.arg(installation_id) AND user_id = sqlc.arg(user_id);

-- name: DeleteDeadToken :exec
-- Only while it is still the token FCM refused.
DELETE FROM device_tokens WHERE installation_id = sqlc.arg(installation_id) AND token = sqlc.arg(token);

-- name: ListPushDevices :many
-- Where an account can be reached now: a live session, and no heartbeat saying
-- notifications are off (or that it is not Android).
SELECT k.installation_id, k.token FROM device_tokens k
JOIN sessions s ON s.id = k.session_id
JOIN users u ON u.id = k.user_id
WHERE k.user_id = sqlc.arg(user_id) AND s.expires_at > sqlc.arg(now) AND u.demo = 0
  AND NOT EXISTS (SELECT 1 FROM client_installations p WHERE p.installation_id = k.installation_id
    AND (p.push_enabled = 0 OR p.platform <> 'android'))
ORDER BY k.installation_id LIMIT 20;

-- name: CountDeviceTokens :one
SELECT COUNT(*) AS devices, COUNT(DISTINCT user_id) AS accounts FROM device_tokens;
