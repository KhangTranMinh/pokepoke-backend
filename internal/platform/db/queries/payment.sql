-- Virtual cards of the simulated gateway (docs/plan.md s.13.6).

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
