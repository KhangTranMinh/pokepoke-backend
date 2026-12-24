-- +goose Up
CREATE TABLE pokemon (
  id           INTEGER PRIMARY KEY,           -- id PokeAPI
  name         TEXT NOT NULL UNIQUE,
  position     INTEGER NOT NULL UNIQUE,       -- thứ tự trong /pokemon của PokeAPI (không sắp theo id: form 10001+ nằm cuối)
  types        TEXT NOT NULL DEFAULT '[]',    -- JSON array key, điền khi có detail
  image_status TEXT NOT NULL DEFAULT 'pending' CHECK (image_status IN ('pending','cached','missing')),
  updated_at   INTEGER NOT NULL               -- epoch millis (toàn bộ thời gian lưu kiểu này)
);

CREATE TABLE pokemon_detail (
  pokemon_id INTEGER PRIMARY KEY REFERENCES pokemon(id) ON DELETE CASCADE,
  payload    TEXT NOT NULL,                   -- JSON đã map sẵn theo api.md §3.2 (không có URL ảnh)
  fetched_at INTEGER NOT NULL
);

CREATE TABLE sync_state (
  key        TEXT PRIMARY KEY,
  value      TEXT NOT NULL,
  updated_at INTEGER NOT NULL
);

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
