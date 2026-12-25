-- Subscriptions (docs/api.md s.19.3).

-- name: GetSubscription :one
SELECT * FROM subscriptions WHERE user_id = ?;

-- name: PutSubscription :exec
-- One row per account: a new run of a plan replaces the old one.
INSERT INTO subscriptions (user_id, id, plan_id, next_plan_id, status, anchor_at, anchor_index, period_no, period_start,
  period_end, grace_ends_at, due_at, attempts, renewals, test_mode, card_id, card_last4, order_ref, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (user_id) DO UPDATE SET id = excluded.id, plan_id = excluded.plan_id, next_plan_id = excluded.next_plan_id,
  status = excluded.status, anchor_at = excluded.anchor_at, anchor_index = excluded.anchor_index,
  period_no = excluded.period_no, period_start = excluded.period_start, period_end = excluded.period_end,
  grace_ends_at = excluded.grace_ends_at, due_at = excluded.due_at, attempts = excluded.attempts,
  renewals = excluded.renewals, test_mode = excluded.test_mode, card_id = excluded.card_id,
  card_last4 = excluded.card_last4, order_ref = excluded.order_ref, created_at = excluded.created_at,
  updated_at = excluded.updated_at;

-- name: DueSubscriptions :many
SELECT user_id FROM subscriptions WHERE status != 'expired' AND due_at <= ? ORDER BY due_at, user_id LIMIT sqlc.arg(row_limit);

-- name: PostponeSubscription :exec
UPDATE subscriptions SET due_at = ? WHERE user_id = ?;

-- name: InsertSubscriptionPeriod :exec
INSERT INTO subscription_periods (user_id, subscription_id, period_no, plan_id, starts_at, ends_at, test_mode, order_ref, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListSubscriptionPeriods :many
SELECT * FROM subscription_periods WHERE user_id = ? ORDER BY created_at DESC, rowid DESC LIMIT sqlc.arg(row_limit);

-- name: GetTestAccount :one
SELECT * FROM test_accounts WHERE user_id = ?;

-- name: AddTestAccount :execrows
INSERT OR IGNORE INTO test_accounts (user_id, marked_by, created_at) VALUES (?, ?, ?);

-- name: RemoveTestAccount :execrows
DELETE FROM test_accounts WHERE user_id = ?;

-- name: ListTestAccounts :many
SELECT sqlc.embed(a), u.email FROM test_accounts a JOIN users u ON u.id = a.user_id
ORDER BY a.created_at DESC, a.user_id LIMIT sqlc.arg(row_limit);

-- name: AdminListSubscriptions :many
-- '' and 0 = no filter. test_account = marked now; test_mode is of the running period.
SELECT sqlc.embed(s), u.email,
  EXISTS (SELECT 1 FROM test_accounts a WHERE a.user_id = s.user_id) AS test_account
FROM subscriptions s JOIN users u ON u.id = s.user_id
WHERE (CAST(sqlc.arg(status) AS TEXT) = '' OR s.status = CAST(sqlc.arg(status) AS TEXT))
  AND (CAST(sqlc.arg(plan_id) AS TEXT) = '' OR s.plan_id = CAST(sqlc.arg(plan_id) AS TEXT))
  AND (CAST(sqlc.arg(test_only) AS INTEGER) = 0 OR EXISTS (SELECT 1 FROM test_accounts a WHERE a.user_id = s.user_id))
ORDER BY s.created_at DESC, s.user_id LIMIT sqlc.arg(row_limit) OFFSET sqlc.arg(row_offset);

-- name: AdminCountSubscriptions :one
SELECT COUNT(*) FROM subscriptions s
WHERE (CAST(sqlc.arg(status) AS TEXT) = '' OR s.status = CAST(sqlc.arg(status) AS TEXT))
  AND (CAST(sqlc.arg(plan_id) AS TEXT) = '' OR s.plan_id = CAST(sqlc.arg(plan_id) AS TEXT))
  AND (CAST(sqlc.arg(test_only) AS INTEGER) = 0 OR EXISTS (SELECT 1 FROM test_accounts a WHERE a.user_id = s.user_id));
