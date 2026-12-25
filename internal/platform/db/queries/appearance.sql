-- Avatar, frame, theme, icon (docs/api.md s.20).

-- name: GetAppearance :one
SELECT * FROM user_appearance WHERE user_id = ?;

-- name: PutAppearance :exec
INSERT INTO user_appearance (user_id, avatar_pokemon_id, frame_id, theme_id, icon_id, updated_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (user_id) DO UPDATE SET avatar_pokemon_id = excluded.avatar_pokemon_id, frame_id = excluded.frame_id,
  theme_id = excluded.theme_id, icon_id = excluded.icon_id, updated_at = excluded.updated_at;
