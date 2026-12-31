-- User segments (docs/design.md 13.8). The query that selects the members is
-- built in Go from fixed pieces (internal/feature/crm/segment), not here.

-- name: ListSegments :many
SELECT * FROM segments ORDER BY name LIMIT 500;

-- name: GetSegment :one
SELECT * FROM segments WHERE id = ?;

-- name: CountSegmentsNamed :one
-- Another segment (than id) with this name, ignoring case.
SELECT COUNT(*) FROM segments WHERE name = sqlc.arg(name) AND id <> sqlc.arg(id);

-- name: CountSegments :one
SELECT COUNT(*) FROM segments;

-- name: InsertSegment :one
INSERT INTO segments (name, definition, created_at, created_by, updated_at, updated_by)
VALUES (sqlc.arg(name), sqlc.arg(definition), sqlc.arg(at), sqlc.arg(actor), sqlc.arg(at), sqlc.arg(actor))
RETURNING id;

-- name: UpdateSegment :exec
UPDATE segments SET name = sqlc.arg(name), definition = sqlc.arg(definition), revision = revision + 1,
  updated_at = sqlc.arg(at), updated_by = sqlc.arg(actor)
WHERE id = sqlc.arg(id);

-- name: DeleteSegment :exec
DELETE FROM segments WHERE id = ?;

-- name: InsertSegmentHistory :exec
INSERT INTO segment_history (segment_id, action, old_name, old_value, new_name, new_value, changed_at, changed_by, request_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListSegmentHistory :many
-- segment_id 0 = every segment.
SELECT * FROM segment_history
WHERE (CAST(sqlc.arg(segment_id) AS INTEGER) = 0 OR segment_id = sqlc.arg(segment_id))
ORDER BY id DESC LIMIT sqlc.arg(row_limit);

-- name: ListAppVersions :many
SELECT DISTINCT app_version FROM client_installations WHERE user_id IS NOT NULL LIMIT sqlc.arg(row_limit);
