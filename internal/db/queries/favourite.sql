-- name: GetFavouriteAddedAt :one
SELECT added_at FROM favourites WHERE user_id = ? AND pokemon_id = ?;

-- name: CountFavourites :one
SELECT COUNT(*) FROM favourites WHERE user_id = ?;

-- name: InsertFavourite :exec
INSERT INTO favourites (user_id, pokemon_id, added_at) VALUES (?, ?, ?);

-- name: DeleteFavourite :exec
DELETE FROM favourites WHERE user_id = ? AND pokemon_id = ?;

-- name: ListFavourites :many
SELECT p.id, p.name, p.types, p.image_status, f.added_at
FROM favourites f JOIN pokemon p ON p.id = f.pokemon_id
WHERE f.user_id = ?
ORDER BY f.added_at DESC, f.rowid DESC;
