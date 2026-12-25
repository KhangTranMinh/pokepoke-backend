-- name: InsertUser :exec
INSERT INTO users (id, email, email_verified_at, password_hash, display_name, created_at) VALUES (?, ?, ?, ?, ?, ?);

-- name: GetUser :one
SELECT id, email, email_verified_at, password_hash, display_name, created_at, demo FROM users WHERE id = ?;

-- name: GetUserByEmail :one
SELECT id, email, email_verified_at, password_hash, display_name, created_at, demo FROM users WHERE email = ?;

-- name: UpdateDisplayName :execrows
UPDATE users SET display_name = ? WHERE id = ?;

-- name: DeleteUser :execrows
DELETE FROM users WHERE id = ?;

-- name: InsertIdentity :exec
INSERT INTO user_identities (provider, subject, user_id, email, created_at) VALUES (?, ?, ?, ?, ?);

-- name: GetIdentity :one
SELECT provider, subject, user_id, email, created_at FROM user_identities WHERE provider = ? AND subject = ?;

-- name: ListIdentityProviders :many
SELECT provider FROM user_identities WHERE user_id = ? ORDER BY provider;

-- name: InsertSession :exec
INSERT INTO sessions (id, user_id, token_hash, device_name, created_at, last_used_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: GetSessionByHash :one
SELECT id, user_id, token_hash, device_name, created_at, last_used_at, expires_at, rotated_at FROM sessions WHERE token_hash = ?;

-- name: GetSessionByPrevHash :one
SELECT id, user_id, token_hash, device_name, created_at, last_used_at, expires_at, rotated_at FROM sessions WHERE prev_token_hash = ?;

-- name: RotateSession :execrows
-- Compare-and-swap on the current hash, so two concurrent refreshes cannot both
-- rotate from the same state. SET expressions see the row as it was before.
UPDATE sessions
SET prev_token_hash = token_hash,
    token_hash      = sqlc.arg(new_hash),
    rotated_at      = sqlc.arg(rotated_at),
    last_used_at    = sqlc.arg(last_used_at),
    expires_at      = sqlc.arg(expires_at)
WHERE id = sqlc.arg(id) AND token_hash = sqlc.arg(current_hash);

-- name: DeleteSessionByRefreshHash :exec
DELETE FROM sessions WHERE token_hash = sqlc.arg(hash) OR prev_token_hash = sqlc.arg(hash);

-- name: DeleteUserSession :execrows
DELETE FROM sessions WHERE id = ? AND user_id = ?;

-- name: ListUserSessions :many
SELECT id, device_name, created_at, last_used_at, expires_at FROM sessions WHERE user_id = ? ORDER BY last_used_at DESC, created_at DESC;

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions WHERE expires_at <= ?;
