-- name: UpsertPokemon :exec
INSERT INTO pokemon (id, name, position, updated_at) VALUES (?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET name = excluded.name, position = excluded.position, updated_at = excluded.updated_at;

-- name: CountPokemon :one
SELECT COUNT(*) FROM pokemon;
