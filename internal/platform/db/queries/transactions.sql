-- Transaction history (docs/api.md s.19.4). Lines are only ever added.

-- name: ListPaymentTransactions :many
-- product_type: '' = everything, 'topup' or 'subscription'. A refund copies what it takes back, so credits tells
-- the two apart on every line (NULL = not a top up).
SELECT * FROM payment_transactions
WHERE user_id = sqlc.arg(user_id) AND seq < sqlc.arg(before_seq)
  AND (CAST(sqlc.arg(product_type) AS TEXT) = ''
       OR (credits IS NOT NULL) = (CAST(sqlc.arg(product_type) AS TEXT) = 'topup'))
ORDER BY seq DESC LIMIT sqlc.arg(row_limit);

-- name: AdminListPaymentTransactions :many
-- Every account's lines; '' = no filter. refunded = its order has a refund line.
SELECT sqlc.embed(t), COALESCE(u.email, '') AS email,
  EXISTS (SELECT 1 FROM payment_transactions r
          WHERE r.order_ref = t.order_ref AND r.kind = 'refund' AND r.status = 'succeeded') AS refunded
FROM payment_transactions t LEFT JOIN users u ON u.id = t.user_id
WHERE (CAST(sqlc.arg(user_id) AS TEXT) = '' OR t.user_id = CAST(sqlc.arg(user_id) AS TEXT))
  AND (CAST(sqlc.arg(status) AS TEXT) = '' OR t.status = CAST(sqlc.arg(status) AS TEXT))
  AND t.seq < sqlc.arg(before_seq)
ORDER BY t.seq DESC LIMIT sqlc.arg(row_limit);

-- name: GetPaymentTransaction :one
SELECT sqlc.embed(t), COALESCE(u.email, '') AS email
FROM payment_transactions t LEFT JOIN users u ON u.id = t.user_id
WHERE t.id = ?;

-- name: ListSucceededPaymentTransactionsByOrder :many
-- At most the charge of an order and its refund.
SELECT * FROM payment_transactions WHERE order_ref = ? AND status = 'succeeded' ORDER BY seq;
