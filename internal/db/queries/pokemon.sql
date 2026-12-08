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

-- name: GetPokemon :one
SELECT id, name, position, types, image_status FROM pokemon WHERE id = ?;

-- name: GetPokemonDetail :one
SELECT payload, fetched_at FROM pokemon_detail WHERE pokemon_id = ?;

-- name: UpsertPokemonDetail :exec
INSERT INTO pokemon_detail (pokemon_id, payload, fetched_at) VALUES (?, ?, ?)
ON CONFLICT (pokemon_id) DO UPDATE SET payload = excluded.payload, fetched_at = excluded.fetched_at;

-- name: SetPokemonTypes :exec
UPDATE pokemon SET types = ? WHERE id = ?;

-- name: ListVisibleWithoutDetail :many
SELECT p.id FROM pokemon p LEFT JOIN pokemon_detail d ON d.pokemon_id = p.id
WHERE p.position >= 0 AND d.pokemon_id IS NULL ORDER BY p.position;

-- name: ListPendingImages :many
SELECT id FROM pokemon WHERE position >= 0 AND image_status = 'pending' ORDER BY position LIMIT ?;

-- name: SetImageStatus :exec
UPDATE pokemon SET image_status = ? WHERE id = ?;
