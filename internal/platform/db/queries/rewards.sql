-- Reward shop (docs/api.md s.18).

-- name: ListRewardsForUser :many
SELECT sqlc.embed(r),
  EXISTS (SELECT 1 FROM reward_order_items o WHERE o.user_id = sqlc.arg(user_id) AND o.reward_id = r.id) AS owned,
  EXISTS (SELECT 1 FROM cart_items c WHERE c.user_id = sqlc.arg(user_id) AND c.reward_id = r.id) AS in_cart
FROM rewards r ORDER BY r.id DESC;

-- name: GetReward :one
SELECT sqlc.embed(r),
  (SELECT COUNT(*) FROM reward_order_items o WHERE o.reward_id = r.id) AS redeemed
FROM rewards r WHERE r.id = ?;

-- name: ListRewards :many
SELECT sqlc.embed(r),
  (SELECT COUNT(*) FROM reward_order_items o WHERE o.reward_id = r.id) AS redeemed
FROM rewards r WHERE r.id < sqlc.arg(before_id)
ORDER BY r.id DESC LIMIT sqlc.arg(row_limit);

-- name: ListRewardCards :many
SELECT id, card_id FROM rewards;

-- name: ListRewardImages :many
SELECT id, card_image, image_file FROM rewards ORDER BY id;

-- name: InsertReward :one
INSERT INTO rewards (card_id, card_set, card_image, image_file, name, rarity, price, stock, enabled, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id;

-- name: UpdateReward :execrows
UPDATE rewards SET name = ?, rarity = ?, price = ?, updated_at = ? WHERE id = ?;

-- name: SetRewardEnabled :execrows
UPDATE rewards SET enabled = ?, updated_at = ? WHERE id = ?;

-- name: AddRewardStock :one
UPDATE rewards SET stock = stock + sqlc.arg(delta), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND stock + sqlc.arg(delta) BETWEEN 0 AND CAST(sqlc.arg(max_stock) AS INTEGER)
RETURNING stock;

-- name: ListRewardOrderLines :many
SELECT o.id AS order_id, o.total, o.created_at, u.email, i.reward_id, i.price, r.name
FROM reward_orders o
JOIN users u ON u.id = o.user_id
JOIN reward_order_items i ON i.order_id = o.id
JOIN rewards r ON r.id = i.reward_id
WHERE o.id IN (SELECT p.id FROM reward_orders p WHERE p.id < sqlc.arg(before_id) ORDER BY p.id DESC LIMIT sqlc.arg(row_limit))
ORDER BY o.id DESC, i.reward_id;

-- name: GetRewardForUser :one
SELECT sqlc.embed(r),
  EXISTS (SELECT 1 FROM reward_order_items o WHERE o.user_id = sqlc.arg(user_id) AND o.reward_id = r.id) AS owned,
  EXISTS (SELECT 1 FROM cart_items c WHERE c.user_id = sqlc.arg(user_id) AND c.reward_id = r.id) AS in_cart
FROM rewards r WHERE r.id = sqlc.arg(id);

-- name: ListCartItems :many
SELECT sqlc.embed(r), c.added_at,
  EXISTS (SELECT 1 FROM reward_order_items o WHERE o.user_id = c.user_id AND o.reward_id = r.id) AS owned
FROM cart_items c JOIN rewards r ON r.id = c.reward_id
WHERE c.user_id = ?
ORDER BY c.added_at DESC, r.id DESC;

-- name: CountCartItems :one
SELECT COUNT(*) FROM cart_items WHERE user_id = ?;

-- name: InsertCartItem :exec
INSERT INTO cart_items (user_id, reward_id, added_at) VALUES (?, ?, ?)
ON CONFLICT (user_id, reward_id) DO NOTHING;

-- name: DeleteCartItem :exec
DELETE FROM cart_items WHERE user_id = ? AND reward_id = ?;

-- name: TakeRewardStock :execrows
UPDATE rewards SET stock = stock - 1, updated_at = ? WHERE id = ? AND stock > 0 AND enabled = 1;

-- name: GetRewardOrderByCheckout :one
SELECT id, total FROM reward_orders WHERE user_id = ? AND checkout_id = ?;

-- name: ListRewardOrderPrices :many
SELECT reward_id, price FROM reward_order_items WHERE order_id = ? ORDER BY reward_id;

-- name: InsertRewardOrder :one
INSERT INTO reward_orders (user_id, checkout_id, total, balance_after, created_at)
VALUES (?, ?, ?, ?, ?) RETURNING id;

-- name: InsertRewardOrderItem :exec
INSERT INTO reward_order_items (order_id, user_id, reward_id, price) VALUES (?, ?, ?, ?);

-- name: ListCollection :many
SELECT sqlc.embed(r), o.created_at AS redeemed_at
FROM reward_order_items i
JOIN reward_orders o ON o.id = i.order_id
JOIN rewards r ON r.id = i.reward_id
WHERE i.user_id = ?
ORDER BY o.created_at DESC, o.id DESC, r.id DESC;
