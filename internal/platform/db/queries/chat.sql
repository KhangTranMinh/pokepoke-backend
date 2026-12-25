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

-- name: GetChatReply :one
-- The stored answer of a message, unless it is older than the given time.
SELECT response FROM chat_replies
WHERE user_id = sqlc.arg(user_id) AND message_id = sqlc.arg(message_id) AND created_at > sqlc.arg(after);

-- name: SaveChatReply :exec
-- Only called when GetChatReply found nothing: a row in the way is an expired one.
INSERT INTO chat_replies (user_id, message_id, response, created_at) VALUES (?, ?, ?, ?)
ON CONFLICT (user_id, message_id) DO UPDATE SET response = excluded.response, created_at = excluded.created_at;

-- name: DeleteChatReplies :execrows
DELETE FROM chat_replies WHERE created_at <= ?;

-- name: CountChatIntents :many
-- From the chat_asked events: they carry the intent and nothing of the question.
SELECT CAST(COALESCE(json_extract(properties, '$.intent'), '') AS TEXT) AS intent,
  CAST(SUM(CASE WHEN occurred_at >= sqlc.arg(day_since) THEN 1 ELSE 0 END) AS INTEGER) AS day_count,
  COUNT(*) AS week_count
FROM events
WHERE name = 'chat_asked' AND occurred_at >= sqlc.arg(week_since)
GROUP BY 1
ORDER BY week_count DESC, intent;
