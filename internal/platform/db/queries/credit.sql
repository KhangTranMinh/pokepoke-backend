-- Credit ledger (docs/api.md s.14).

-- name: GetCreditAccount :one
SELECT * FROM credit_accounts WHERE user_id = ?;

-- name: InsertCreditAccount :execrows
INSERT INTO credit_accounts (user_id, balance, updated_at) VALUES (?, ?, ?)
ON CONFLICT (user_id) DO NOTHING;

-- name: AddCreditBalance :one
UPDATE credit_accounts SET balance = balance + sqlc.arg(amount), updated_at = sqlc.arg(updated_at)
WHERE user_id = sqlc.arg(user_id) RETURNING balance;

-- name: InsertCreditEntry :one
INSERT INTO credit_entries (user_id, amount, balance_after, reason, idempotency_key, note, actor, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?) RETURNING id;

-- name: GetCreditEntryByKey :one
SELECT * FROM credit_entries WHERE user_id = ? AND idempotency_key = ?;

-- name: ListCreditEntries :many
SELECT * FROM credit_entries
WHERE user_id = sqlc.arg(user_id) AND id < sqlc.arg(before_id)
ORDER BY id DESC LIMIT sqlc.arg(row_limit);
