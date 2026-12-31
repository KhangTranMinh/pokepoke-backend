-- CRM campaigns: definitions, status, numbers (docs/design.md 13.8).

-- name: ListCampaigns :many
SELECT * FROM campaigns ORDER BY status = 'ended', id DESC LIMIT sqlc.arg(row_limit);

-- name: ListRunningCampaigns :many
SELECT * FROM campaigns WHERE status = 'running' ORDER BY id LIMIT sqlc.arg(row_limit);

-- name: GetCampaign :one
SELECT * FROM campaigns WHERE id = ?;

-- name: CountCampaigns :one
SELECT COUNT(*) FROM campaigns;

-- name: CountCampaignsNamed :one
SELECT COUNT(*) FROM campaigns WHERE name = sqlc.arg(name) AND id <> sqlc.arg(id);

-- name: CampaignNamesUsingSegment :many
SELECT name FROM campaigns WHERE segment_id = sqlc.arg(segment_id) AND status <> 'ended' ORDER BY name LIMIT 20;

-- name: InsertCampaign :one
INSERT INTO campaigns (name, kind, segment_id, send_at, trigger_event, wait_seconds, goal_event, category, template,
  content, link, image_url, expiry_seconds, channel_inapp, channel_push, created_at, created_by, updated_at, updated_by)
VALUES (sqlc.arg(name), sqlc.arg(kind), sqlc.arg(segment_id), sqlc.arg(send_at), sqlc.arg(trigger_event), sqlc.arg(wait_seconds),
  sqlc.arg(goal_event), sqlc.arg(category), sqlc.arg(template), sqlc.arg(content), sqlc.arg(link), sqlc.arg(image_url),
  sqlc.arg(expiry_seconds), sqlc.arg(channel_inapp), sqlc.arg(channel_push), sqlc.arg(at), sqlc.arg(actor), sqlc.arg(at), sqlc.arg(actor))
RETURNING id;

-- name: UpdateCampaign :exec
UPDATE campaigns SET name = sqlc.arg(name), kind = sqlc.arg(kind), segment_id = sqlc.arg(segment_id), send_at = sqlc.arg(send_at),
  trigger_event = sqlc.arg(trigger_event), wait_seconds = sqlc.arg(wait_seconds), goal_event = sqlc.arg(goal_event),
  category = sqlc.arg(category), template = sqlc.arg(template), content = sqlc.arg(content), link = sqlc.arg(link),
  image_url = sqlc.arg(image_url), expiry_seconds = sqlc.arg(expiry_seconds),
  channel_inapp = sqlc.arg(channel_inapp), channel_push = sqlc.arg(channel_push), revision = revision + 1,
  updated_at = sqlc.arg(at), updated_by = sqlc.arg(actor)
WHERE id = sqlc.arg(id);

-- name: SetCampaignStatus :exec
UPDATE campaigns SET status = sqlc.arg(status), started_at = sqlc.arg(started_at), scanned_until = sqlc.arg(scanned_until),
  send_at = sqlc.arg(send_at), revision = revision + 1, updated_at = sqlc.arg(at), updated_by = sqlc.arg(actor)
WHERE id = sqlc.arg(id);

-- name: EndFinishedCampaign :execrows
-- A one-off campaign with nothing left to do.
UPDATE campaigns SET status = 'ended', revision = revision + 1, updated_at = sqlc.arg(at), updated_by = 'system'
WHERE campaigns.id = sqlc.arg(id) AND status = 'running' AND kind = 'once' AND enrolled_at > 0
  AND send_at + expiry_seconds * 1000 <= sqlc.arg(at)
  AND NOT EXISTS (SELECT 1 FROM campaign_entries e WHERE e.campaign_id = campaigns.id AND e.state = 'waiting');

-- name: SetScannedUntil :exec
UPDATE campaigns SET scanned_until = sqlc.arg(scanned_until) WHERE id = sqlc.arg(id) AND scanned_until < sqlc.arg(scanned_until);

-- name: SetMemberCursor :exec
UPDATE campaigns SET member_cursor = sqlc.arg(member_cursor), enrolled_at = sqlc.arg(enrolled_at) WHERE id = sqlc.arg(id);

-- name: CancelWaitingEntries :exec
UPDATE campaign_entries SET state = 'blocked', reason = sqlc.arg(reason), decided_at = sqlc.arg(at)
WHERE campaign_id = sqlc.arg(campaign_id) AND state = 'waiting';

-- name: CancelCampaignMessages :exec
-- What was not seen yet: a push that already went out stays "sent".
UPDATE campaign_messages SET
  cancelled_at = CASE WHEN sent_at = 0 THEN sqlc.arg(at) ELSE 0 END,
  cancel_reason = CASE WHEN sent_at = 0 THEN CAST(sqlc.arg(reason) AS TEXT) ELSE '' END,
  send_state = CASE WHEN send_state = '' THEN '' ELSE 'done' END
WHERE campaign_id = sqlc.arg(campaign_id) AND shown_at = 0 AND clicked_at = 0 AND dismissed_at = 0 AND cancelled_at = 0
  AND (channel = 'inapp' OR send_state IN ('queued', 'sending'));

-- name: CancelAllMessages :exec
UPDATE campaign_messages SET
  cancelled_at = CASE WHEN sent_at = 0 THEN sqlc.arg(at) ELSE 0 END,
  cancel_reason = CASE WHEN sent_at = 0 THEN CAST(sqlc.arg(reason) AS TEXT) ELSE '' END,
  send_state = CASE WHEN send_state = '' THEN '' ELSE 'done' END
WHERE shown_at = 0 AND clicked_at = 0 AND dismissed_at = 0 AND cancelled_at = 0
  AND (channel = 'inapp' OR send_state IN ('queued', 'sending'));

-- name: GetCrmState :one
SELECT * FROM crm_state WHERE id = 1;

-- name: SetCrmState :execrows
UPDATE crm_state SET stopped = sqlc.arg(stopped), changed_at = sqlc.arg(at), changed_by = sqlc.arg(actor)
WHERE id = 1 AND stopped <> sqlc.arg(stopped);

-- name: CountEntriesByState :many
SELECT campaign_id, state, COUNT(*) AS total FROM campaign_entries WHERE test = 0 GROUP BY campaign_id, state;

-- name: CountMessageActions :many
SELECT campaign_id,
  CAST(SUM(channel = 'inapp' AND shown_at > 0) AS INTEGER) AS shown,
  CAST(SUM(channel = 'inapp' AND clicked_at > 0) AS INTEGER) AS clicked,
  CAST(SUM(channel = 'push' AND sent_at > 0) AS INTEGER) AS pushed,
  CAST(SUM(channel = 'push' AND clicked_at > 0) AS INTEGER) AS opened,
  CAST(SUM(channel = 'push' AND cancelled_at > 0) AS INTEGER) AS dropped
FROM campaign_messages WHERE test = 0 GROUP BY campaign_id;
