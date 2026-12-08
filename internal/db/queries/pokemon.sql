-- name: UpsertPokemon :exec
INSERT INTO pokemon (id, name, position, updated_at) VALUES (?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET name = excluded.name, position = excluded.position, updated_at = excluded.updated_at;

-- name: CountPokemon :one
SELECT COUNT(*) FROM pokemon;

-- name: HideAllPokemon :exec
-- Catalog sync step 1: every item gets its hidden position -id (unique because
-- ids are unique), freeing all non-negative positions before the upsert.
UPDATE pokemon SET position = -id WHERE position >= 0;

-- name: CountVisiblePokemon :one
SELECT COUNT(*) FROM pokemon WHERE position >= 0;

-- name: ListVisiblePokemon :many
SELECT id, name, types, image_status FROM pokemon WHERE position >= 0 ORDER BY position LIMIT ? OFFSET ?;
