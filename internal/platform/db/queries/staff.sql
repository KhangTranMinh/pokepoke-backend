-- Accounts of /admin (internal/admin/staff).

-- name: ListStaff :many
-- Without the hashes: the list is shown on a page.
SELECT username, area, created_at, created_by FROM admin_staff ORDER BY area, username;

-- name: GetStaff :one
SELECT * FROM admin_staff WHERE username = ?;

-- name: InsertStaff :execrows
INSERT INTO admin_staff (username, area, password_hash, created_at, created_by)
VALUES (?, ?, ?, ?, ?) ON CONFLICT (username) DO NOTHING;

-- name: SetStaffPassword :execrows
UPDATE admin_staff SET password_hash = sqlc.arg(password_hash) WHERE username = sqlc.arg(username);

-- name: DeleteStaff :execrows
DELETE FROM admin_staff WHERE username = ?;
