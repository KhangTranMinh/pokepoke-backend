-- CRM campaigns: the push messages to send (docs/design.md s.13.8).

-- name: ListDuePushMessages :many
SELECT m.id, m.entry_id, m.campaign_id, m.user_id, m.test, m.expires_at, m.send_state, m.counted_at, m.sent_at, e.occurred_at,
  c.status, c.category, c.content, c.link, c.image_url, c.goal_event
FROM campaign_messages m
JOIN campaigns c ON c.id = m.campaign_id
JOIN campaign_entries e ON e.id = m.entry_id
WHERE m.send_state IN ('queued', 'sending') AND m.next_try_at <= sqlc.arg(now)
ORDER BY m.next_try_at, m.id LIMIT sqlc.arg(row_limit);

-- name: CountPushesSince :one
-- Promotions pushed (or possibly pushed) to one account after since.
SELECT COUNT(*) FROM campaign_messages m JOIN campaigns c ON c.id = m.campaign_id
WHERE m.user_id = sqlc.arg(user_id) AND m.channel = 'push' AND m.test = 0 AND c.category = 'promotion'
  AND m.counted_at > sqlc.arg(since) AND m.id <> sqlc.arg(except_id);

-- name: DelayPush :exec
UPDATE campaign_messages SET next_try_at = sqlc.arg(next_try_at)
WHERE id = sqlc.arg(id) AND send_state IN ('queued', 'sending');

-- name: ClaimPush :execrows
UPDATE campaign_messages SET send_state = 'sending', next_try_at = sqlc.arg(next_try_at),
  counted_at = CASE WHEN counted_at = 0 THEN sqlc.arg(at) ELSE counted_at END
WHERE id = sqlc.arg(id) AND send_state IN ('queued', 'sending') AND next_try_at <= sqlc.arg(at);

-- name: FinishPush :exec
UPDATE campaign_messages SET send_state = 'done', sent_at = sqlc.arg(sent_at), counted_at = sqlc.arg(counted_at),
  push_error = sqlc.arg(push_error), cancelled_at = sqlc.arg(cancelled_at), cancel_reason = sqlc.arg(cancel_reason)
WHERE id = sqlc.arg(id) AND send_state IN ('queued', 'sending');

-- name: RetryPush :exec
UPDATE campaign_messages SET next_try_at = sqlc.arg(next_try_at), push_error = sqlc.arg(push_error)
WHERE id = sqlc.arg(id) AND send_state = 'sending';

-- name: MarkPushAccepted :exec
-- Also after a cancel that came while FCM was being called: it did go out.
UPDATE campaign_messages SET sent_at = sqlc.arg(at), counted_at = CASE WHEN counted_at = 0 THEN sqlc.arg(at) ELSE counted_at END,
  cancelled_at = 0, cancel_reason = ''
WHERE id = sqlc.arg(id) AND sent_at = 0;

-- name: ListDeliveries :many
SELECT * FROM campaign_push_deliveries WHERE message_id = ? ORDER BY installation_id;

-- name: SaveDelivery :exec
INSERT INTO campaign_push_deliveries (message_id, installation_id, state, attempts, next_try_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (message_id, installation_id) DO UPDATE SET state = excluded.state, attempts = excluded.attempts,
  next_try_at = excluded.next_try_at, updated_at = excluded.updated_at;

-- name: CancelEntryChannel :exec
-- The other channel of an entry that reached the user.
UPDATE campaign_messages SET
  cancelled_at = CASE WHEN sent_at = 0 THEN sqlc.arg(at) ELSE 0 END,
  cancel_reason = CASE WHEN sent_at = 0 THEN CAST(sqlc.arg(reason) AS TEXT) ELSE '' END,
  send_state = CASE WHEN send_state = '' THEN '' ELSE 'done' END
WHERE entry_id = sqlc.arg(entry_id) AND channel = sqlc.arg(channel) AND shown_at = 0 AND clicked_at = 0 AND dismissed_at = 0
  AND cancelled_at = 0 AND (channel = 'inapp' OR send_state IN ('queued', 'sending'));

-- name: GetPushMessage :one
SELECT entry_id, campaign_id, clicked_at FROM campaign_messages WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id) AND channel = 'push';

-- name: CountPushConfigErrors :one
SELECT COUNT(*) FROM campaign_messages WHERE send_state = 'sending' AND push_error = 'config';

-- name: GetPushTimes :one
SELECT sent_at, counted_at, push_error FROM campaign_messages WHERE id = ?;
