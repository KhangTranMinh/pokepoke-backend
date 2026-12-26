-- CRM campaigns: in-app messages of one account (docs/api.md s.21). A message is
-- delivered while its campaign runs (a test message: always) and, when it is a
-- promotion, while the account takes promotions (a test message: always).

-- name: ListDeliverableMessages :many
SELECT m.id, m.campaign_id, m.test, m.created_at, m.expires_at, e.occurred_at,
  c.category, c.template, c.content, c.link, c.image_url, c.goal_event
FROM campaign_messages m
JOIN campaigns c ON c.id = m.campaign_id
JOIN campaign_entries e ON e.id = m.entry_id
WHERE m.user_id = sqlc.arg(user_id) AND m.channel = 'inapp' AND m.expires_at > sqlc.arg(now)
  AND m.shown_at = 0 AND m.clicked_at = 0 AND m.dismissed_at = 0 AND m.cancelled_at = 0
  AND (m.test = 1 OR (c.status = 'running'
    AND (c.category = 'service' OR COALESCE((SELECT p.promotions FROM message_preferences p WHERE p.user_id = m.user_id), 1) = 1)))
ORDER BY c.category = 'service' DESC, m.created_at DESC, m.id DESC LIMIT 50;

-- name: ListPendingUsers :many
-- Who has something to fetch, and until when. user_id '' = everybody.
SELECT m.user_id, CAST(MAX(m.expires_at) AS INTEGER) AS expires_at
FROM campaign_messages m JOIN campaigns c ON c.id = m.campaign_id
WHERE (CAST(sqlc.arg(user_id) AS TEXT) = '' OR m.user_id = CAST(sqlc.arg(user_id) AS TEXT))
  AND m.channel = 'inapp' AND m.expires_at > sqlc.arg(now)
  AND m.shown_at = 0 AND m.clicked_at = 0 AND m.dismissed_at = 0 AND m.cancelled_at = 0
  AND (m.test = 1 OR (c.status = 'running'
    AND (c.category = 'service' OR COALESCE((SELECT p.promotions FROM message_preferences p WHERE p.user_id = m.user_id), 1) = 1)))
GROUP BY m.user_id;

-- name: CancelMessage :exec
UPDATE campaign_messages SET cancelled_at = sqlc.arg(at), cancel_reason = sqlc.arg(reason)
WHERE id = sqlc.arg(id) AND shown_at = 0 AND clicked_at = 0 AND dismissed_at = 0 AND cancelled_at = 0;

-- name: GetUserMessage :one
SELECT id, campaign_id, entry_id FROM campaign_messages WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id) AND channel = 'inapp';

-- name: MarkMessageShown :execrows
UPDATE campaign_messages SET shown_at = sqlc.arg(at) WHERE id = sqlc.arg(id) AND shown_at = 0;

-- name: MarkMessageClicked :execrows
UPDATE campaign_messages SET clicked_at = sqlc.arg(at) WHERE id = sqlc.arg(id) AND clicked_at = 0;

-- name: MarkMessageDismissed :execrows
UPDATE campaign_messages SET dismissed_at = sqlc.arg(at) WHERE id = sqlc.arg(id) AND dismissed_at = 0;

-- name: GetPromotions :one
SELECT promotions FROM message_preferences WHERE user_id = ?;

-- name: SetPromotions :exec
INSERT INTO message_preferences (user_id, promotions, updated_at) VALUES (?, ?, ?)
ON CONFLICT (user_id) DO UPDATE SET promotions = excluded.promotions, updated_at = excluded.updated_at;

-- name: GetMessageValues :one
-- The personal variables of one account. '' = empty, the fallback is used.
SELECT u.display_name,
  CAST(COALESCE((SELECT a.balance FROM credit_accounts a WHERE a.user_id = u.id), '') AS TEXT) AS credit,
  CAST(COALESCE((SELECT r.name FROM cart_items c JOIN rewards r ON r.id = c.reward_id
    WHERE c.user_id = u.id AND r.enabled = 1
      AND NOT EXISTS (SELECT 1 FROM reward_order_items o WHERE o.user_id = u.id AND o.reward_id = r.id)
    ORDER BY c.added_at DESC, r.id DESC LIMIT 1), '') AS TEXT) AS reward_name,
  CAST(COALESCE((SELECT d.locale FROM client_installations d WHERE d.user_id = u.id
    ORDER BY d.last_seen_at DESC, d.installation_id LIMIT 1), '') AS TEXT) AS locale
FROM users u WHERE u.id = ?;
