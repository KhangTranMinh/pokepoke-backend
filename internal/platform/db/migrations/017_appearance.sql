-- +goose Up
-- The avatar, frame, theme and app icon an account chose (docs/api.md §20).
-- What a plan no longer covers stays here and is filtered when read. Older
-- binaries ignore this table.
CREATE TABLE user_appearance (
  user_id           TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  avatar_pokemon_id INTEGER,                    -- NULL = the initial of the name
  frame_id          TEXT NOT NULL DEFAULT '',   -- '' = default, like the two below
  theme_id          TEXT NOT NULL DEFAULT '',
  icon_id           TEXT NOT NULL DEFAULT '',
  updated_at        INTEGER NOT NULL            -- epoch millis
);

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
