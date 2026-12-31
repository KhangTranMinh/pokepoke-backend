-- Virtual cards of the simulated gateway (docs/design.md s.13.6).

-- name: ListVirtualCards :many
SELECT * FROM virtual_cards ORDER BY id;

-- name: GetVirtualCard :one
SELECT * FROM virtual_cards WHERE id = ?;

-- name: GetVirtualCardByNumber :one
SELECT * FROM virtual_cards WHERE number = ?;

-- name: AddVirtualCardBalance :one
UPDATE virtual_cards SET balance = balance + sqlc.arg(amount), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) RETURNING balance;

-- name: InsertVirtualCardEntry :one
INSERT INTO virtual_card_entries (card_id, user_id, kind, status, failure_code, amount, requested, balance_after,
  order_ref, idempotency_key, product, renewal, actor, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id;

-- name: GetVirtualCardEntryByKey :one
SELECT * FROM virtual_card_entries WHERE idempotency_key = ?;

-- name: GetSucceededVirtualCardEntry :one
SELECT * FROM virtual_card_entries
WHERE order_ref = sqlc.arg(order_ref) AND kind = sqlc.arg(kind) AND status = 'succeeded';

-- name: ListVirtualCardEntries :many
SELECT sqlc.embed(e), COALESCE(u.email, '') AS email
FROM virtual_card_entries e LEFT JOIN users u ON u.id = e.user_id
WHERE e.card_id = sqlc.arg(card_id) AND e.id < sqlc.arg(before_id)
ORDER BY e.id DESC LIMIT sqlc.arg(row_limit);

-- Payments (docs/api.md s.19.2).

-- name: InsertPayment :exec
INSERT INTO payments (id, user_id, request_id, kind, product_id, amount_vnd, credits, status, token_hash,
  installation_id, session_id, created_at, expires_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetPayment :one
SELECT * FROM payments WHERE id = ?;

-- name: GetPaymentByRequest :one
SELECT * FROM payments WHERE user_id = ? AND request_id = ?;

-- name: OpenPayments :many
SELECT * FROM payments WHERE user_id = ? AND status IN ('pending', 'processing') ORDER BY created_at DESC, id DESC;

-- name: GetPaymentByTokenHash :one
SELECT * FROM payments WHERE token_hash = ?;

-- name: UpdatePayment :exec
-- Everything about a payment that changes; the caller read the row in the same transaction.
UPDATE payments SET request_id = ?, expires_at = ?, status = ?, failure_code = ?, notice = ?, failures = ?, token_hash = ?, card_id = ?, card_last4 = ?,
  submitted_at = ?, ready_at = ?, charge_key = ?, updated_at = ?
WHERE id = ?;

-- name: ExpirePayments :execrows
UPDATE payments SET status = 'expired', card_id = NULL, updated_at = sqlc.arg(now)
WHERE status = 'pending' AND expires_at <= sqlc.arg(now);

-- name: DuePayments :many
SELECT id FROM payments WHERE status = 'processing' AND ready_at <= ? ORDER BY ready_at, id LIMIT 100;

-- name: InsertPaymentTransaction :exec
INSERT INTO payment_transactions (id, user_id, kind, product_id, amount_vnd, status, failure_code, card_id, card_last4,
  credits, period_start, period_end, order_ref, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);
