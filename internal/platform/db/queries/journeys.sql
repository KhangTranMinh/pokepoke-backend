-- User journeys on /admin/crm/journeys (docs/design.md 13.8). All reads, all bounded
-- by an indexed time range or user and a row limit.

-- name: ListJourneyEvents :many
-- Newest first, so that the limit drops the oldest. detail is the screen of a
-- screen_viewed or the kind of a payment event, else empty.
SELECT COALESCE(e.user_id, '') AS user_id, COALESCE(e.installation_id, '') AS installation_id,
  COALESCE(e.session_id, '') AS session_id, COALESCE(e.seq, 0) AS seq, e.name,
  CAST(COALESCE(CASE
    WHEN e.name = 'screen_viewed' THEN json_extract(e.properties, '$.screen')
    WHEN e.name IN ('payment_created', 'payment_succeeded', 'payment_failed') THEN json_extract(e.properties, '$.kind')
  END, '') AS TEXT) AS detail,
  e.occurred_at, e.demo, COALESCE(ci.platform, '') AS platform
FROM events e LEFT JOIN client_installations ci ON ci.installation_id = e.installation_id
WHERE e.occurred_at >= sqlc.arg(since) AND e.occurred_at < sqlc.arg(until)
  AND e.demo >= sqlc.arg(demo_min) AND e.demo <= sqlc.arg(demo_max)
  -- names is ',a,b,': a slice would clash with the numbered parameters.
  AND instr(CAST(sqlc.arg(names) AS TEXT), ',' || e.name || ',') > 0
ORDER BY e.occurred_at DESC
LIMIT sqlc.arg(row_limit);

-- name: ListUserTimeline :many
-- One account, newest first, continuing before (before_at, before_id).
SELECT e.id, COALESCE(e.installation_id, '') AS installation_id, COALESCE(e.session_id, '') AS session_id,
  COALESCE(e.seq, 0) AS seq, e.name, e.source, e.properties, e.occurred_at, COALESCE(ci.platform, '') AS platform
FROM events e LEFT JOIN client_installations ci ON ci.installation_id = e.installation_id
WHERE e.user_id = sqlc.arg(user_id)
  AND e.occurred_at >= sqlc.arg(since) AND e.occurred_at <= sqlc.arg(before_at)
  AND (e.occurred_at < sqlc.arg(before_at) OR e.id < sqlc.arg(before_id))
ORDER BY e.occurred_at DESC, e.id DESC
LIMIT sqlc.arg(row_limit);

-- name: LastUserEventAt :one
SELECT occurred_at FROM events WHERE user_id = sqlc.arg(user_id) AND +name = sqlc.arg(name)
ORDER BY occurred_at DESC LIMIT 1;

-- name: ListUserInstallations :many
SELECT installation_id, platform, flavor, app_version, os_version, device_model, locale, push_enabled, last_seen_at
FROM client_installations WHERE user_id = ?
ORDER BY last_seen_at DESC LIMIT 20;

-- name: IsDemoUser :one
SELECT demo FROM users WHERE id = ?;

-- name: InsertDemoUser :exec
INSERT INTO users (id, email, email_verified_at, password_hash, display_name, created_at, demo)
VALUES (?, ?, NULL, NULL, ?, ?, 1);

-- name: InsertDemoInstallation :exec
INSERT INTO client_installations (
  installation_id, platform, flavor, app_version, build_number, os_version,
  device_model, locale, push_enabled, user_id, first_seen_at, last_seen_at, demo
) VALUES (?, ?, 'dev', ?, ?, ?, ?, ?, 0, ?, ?, ?, 1);

-- name: InsertDemoEvent :exec
INSERT INTO events (id, user_id, installation_id, session_id, seq, name, source, properties, occurred_at, received_at, demo)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1);

-- name: InsertDemoCreditAccount :exec
INSERT INTO credit_accounts (user_id, balance, updated_at) VALUES (?, ?, ?);

-- name: InsertDemoCreditEntry :exec
INSERT INTO credit_entries (user_id, amount, balance_after, reason, idempotency_key, note, actor, created_at)
VALUES (?, ?, ?, ?, ?, 'demo data', 'demo', ?);

-- name: CountDemoUsers :one
SELECT COUNT(*) FROM users WHERE demo = 1;

-- name: CountDemoEvents :one
SELECT COUNT(*) FROM events WHERE demo = 1;

-- name: DeleteDemoEvents :execrows
DELETE FROM events WHERE id IN (SELECT id FROM events WHERE demo = 1 LIMIT sqlc.arg(row_limit));

-- name: DeleteDemoInstallations :execrows
DELETE FROM client_installations WHERE installation_id IN (
  SELECT installation_id FROM client_installations WHERE demo = 1 LIMIT sqlc.arg(row_limit));

-- name: DeleteDemoUsers :execrows
-- Credit and whatever else hangs on the account goes with it (ON DELETE CASCADE).
DELETE FROM users WHERE id IN (SELECT id FROM users WHERE demo = 1 LIMIT sqlc.arg(row_limit));
