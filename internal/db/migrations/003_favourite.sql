-- +goose Up
CREATE TABLE favourites (
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  pokemon_id INTEGER NOT NULL REFERENCES pokemon(id),   -- pokemon rows are never deleted (hidden instead, docs/plan.md §5.1)
  added_at   INTEGER NOT NULL,                          -- epoch millis
  PRIMARY KEY (user_id, pokemon_id)
);

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
