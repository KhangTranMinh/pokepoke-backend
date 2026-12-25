-- name: InsertEvent :execrows
INSERT INTO events (id, user_id, installation_id, session_id, seq, name, source, properties, occurred_at, received_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO NOTHING;

-- name: ListSessionEventUsers :many
-- Who a usage session of an installation belongs to; two rows = ambiguous.
SELECT DISTINCT user_id FROM events
WHERE session_id = sqlc.arg(session_id) AND installation_id = sqlc.arg(installation_id) AND user_id IS NOT NULL
LIMIT 2;

-- name: AttributeSessionEvents :execrows
-- Gives the user to the events of the session that have none. The unary + keeps
-- SQLite from walking events_user (every anonymous event) instead of the session.
UPDATE events SET user_id = sqlc.arg(user_id)
WHERE session_id = sqlc.arg(session_id) AND installation_id = sqlc.arg(installation_id) AND +user_id IS NULL;

-- name: DeleteEventsBefore :execrows
DELETE FROM events WHERE occurred_at < ?;

-- name: CountEventsByName :many
SELECT name, source,
  CAST(SUM(CASE WHEN occurred_at >= sqlc.arg(day_since) THEN 1 ELSE 0 END) AS INTEGER) AS day_count,
  COUNT(*) AS week_count
FROM events
WHERE occurred_at >= sqlc.arg(week_since) AND demo = 0
GROUP BY name, source
ORDER BY week_count DESC, name, source;

-- name: ListLatestEvents :many
SELECT e.id, e.installation_id, e.session_id, e.seq, e.name, e.source, e.properties, e.occurred_at, e.received_at, u.email
FROM events e LEFT JOIN users u ON u.id = e.user_id
WHERE e.demo = 0
ORDER BY e.occurred_at DESC
LIMIT sqlc.arg(row_limit);

-- name: ListLatestEventsByName :many
SELECT e.id, e.installation_id, e.session_id, e.seq, e.name, e.source, e.properties, e.occurred_at, e.received_at, u.email
FROM events e LEFT JOIN users u ON u.id = e.user_id
WHERE e.demo = 0 AND e.name = sqlc.arg(name) AND e.source IN (sqlc.arg(source_a), sqlc.arg(source_b))
ORDER BY e.occurred_at DESC
LIMIT sqlc.arg(row_limit);

-- name: ListLatestEventsBySource :many
SELECT e.id, e.installation_id, e.session_id, e.seq, e.name, e.source, e.properties, e.occurred_at, e.received_at, u.email
FROM events e LEFT JOIN users u ON u.id = e.user_id
WHERE e.demo = 0 AND e.source = sqlc.arg(source)
ORDER BY e.occurred_at DESC
LIMIT sqlc.arg(row_limit);
