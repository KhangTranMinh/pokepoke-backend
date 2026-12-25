-- Chatbot (docs/api.md s.17): what the in-memory index of internal/feature/chat is built from.

-- name: ChatSignature :one
-- Changes whenever something the index holds changed: a catalog sync (updated_at), a stored or refreshed detail
-- (count, newest fetched_at) or a downloaded image (count and sum of cached ids).
SELECT
  (SELECT COUNT(*) FROM pokemon_detail) AS details,
  CAST((SELECT COALESCE(MAX(fetched_at), 0) FROM pokemon_detail) AS INTEGER) AS newest_detail,
  CAST((SELECT COALESCE(MAX(updated_at), 0) FROM pokemon) AS INTEGER) AS newest_catalog,
  (SELECT COUNT(*) FROM pokemon WHERE image_status = 'cached') AS images,
  CAST((SELECT COALESCE(SUM(id), 0) FROM pokemon WHERE image_status = 'cached') AS INTEGER) AS image_ids;

-- name: ListChatPokemon :many
SELECT p.id, p.name, p.types, p.image_status, CAST(COALESCE(d.payload, '') AS TEXT) AS payload
FROM pokemon p LEFT JOIN pokemon_detail d ON d.pokemon_id = p.id
WHERE p.position >= 0 ORDER BY p.position;
