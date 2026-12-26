-- CRM campaigns: who becomes eligible, and what is decided when an entry is due.

-- name: ListTriggerEvents :many
-- New trigger events in the order the server got them. detail_key '' = every
-- event of the name, else only those with that property.
SELECT e.id, e.user_id, e.occurred_at, e.received_at FROM events e JOIN users u ON u.id = e.user_id
WHERE e.name = sqlc.arg(name)
  AND (e.received_at > sqlc.arg(after_received) OR (e.received_at = sqlc.arg(after_received) AND e.id > sqlc.arg(after_id)))
  AND e.occurred_at >= sqlc.arg(since) AND u.demo = 0
  AND (CAST(sqlc.arg(detail_key) AS TEXT) = ''
    OR json_extract(e.properties, '$.' || CAST(sqlc.arg(detail_key) AS TEXT)) = CAST(sqlc.arg(detail) AS TEXT))
ORDER BY e.received_at, e.id LIMIT sqlc.arg(row_limit);

-- name: ListUserTriggerEvents :many
SELECT e.id, e.occurred_at FROM events e JOIN users u ON u.id = e.user_id
WHERE e.user_id = sqlc.arg(user_id) AND e.name = sqlc.arg(name) AND e.occurred_at >= sqlc.arg(since) AND u.demo = 0
  AND (CAST(sqlc.arg(detail_key) AS TEXT) = ''
    OR json_extract(e.properties, '$.' || CAST(sqlc.arg(detail_key) AS TEXT)) = CAST(sqlc.arg(detail) AS TEXT))
ORDER BY e.occurred_at LIMIT 20;

-- name: HasUserEvent :one
-- "has the user done this step since": since is included.
SELECT EXISTS (SELECT 1 FROM events e
  WHERE e.user_id = sqlc.arg(user_id) AND e.name = sqlc.arg(name) AND e.occurred_at >= sqlc.arg(since)
    AND (CAST(sqlc.arg(detail_key) AS TEXT) = ''
      OR json_extract(e.properties, '$.' || CAST(sqlc.arg(detail_key) AS TEXT)) = CAST(sqlc.arg(detail) AS TEXT)));

-- name: InsertEntry :one
-- No row = this occurrence was already entered.
INSERT INTO campaign_entries (campaign_id, user_id, occurrence, occurred_at, due_at, state, test, decided_at, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (campaign_id, user_id, occurrence) DO NOTHING
RETURNING id;

-- name: ListDueEntries :many
SELECT * FROM campaign_entries
WHERE campaign_id = sqlc.arg(campaign_id) AND state = 'waiting' AND due_at <= sqlc.arg(now)
ORDER BY due_at, id LIMIT sqlc.arg(row_limit);

-- name: DecideEntry :execrows
-- The condition makes one of two concurrent runs win.
UPDATE campaign_entries SET state = sqlc.arg(state), reason = sqlc.arg(reason), decided_at = sqlc.arg(at)
WHERE id = sqlc.arg(id) AND state = 'waiting';

-- name: InsertMessage :exec
INSERT INTO campaign_messages (id, entry_id, campaign_id, user_id, channel, test, created_at, expires_at, send_state, next_try_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: CountWaitingMessages :one
SELECT COUNT(*) FROM campaign_messages
WHERE user_id = sqlc.arg(user_id) AND campaign_id = sqlc.arg(campaign_id) AND expires_at > sqlc.arg(now)
  AND test = 0 AND shown_at = 0 AND clicked_at = 0 AND dismissed_at = 0 AND cancelled_at = 0
  AND (channel = 'inapp' OR send_state IN ('queued', 'sending'));

-- name: GetCampaignUser :one
SELECT u.id, u.demo, u.display_name,
  EXISTS (SELECT 1 FROM test_accounts t WHERE t.user_id = u.id) AS test_account,
  CAST(COALESCE((SELECT p.promotions FROM message_preferences p WHERE p.user_id = u.id), 1) AS INTEGER) AS promotions
FROM users u WHERE u.id = ?;

-- name: ListUserDueEntries :many
SELECT * FROM campaign_entries
WHERE campaign_id = sqlc.arg(campaign_id) AND user_id = sqlc.arg(user_id) AND state = 'waiting' AND due_at <= sqlc.arg(now)
ORDER BY due_at, id LIMIT 20;
