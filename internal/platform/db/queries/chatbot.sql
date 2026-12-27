-- Chatbot (docs/api.md s.17): what the in-memory index of internal/feature/chatbot is built from.

-- name: ChatbotSignature :one
-- Changes whenever something the index holds changed: a catalog sync (updated_at), a stored or refreshed detail
-- (count, newest fetched_at) or a downloaded image (count and sum of cached ids).
SELECT
  (SELECT COUNT(*) FROM pokemon_detail) AS details,
  CAST((SELECT COALESCE(MAX(fetched_at), 0) FROM pokemon_detail) AS INTEGER) AS newest_detail,
  CAST((SELECT COALESCE(MAX(updated_at), 0) FROM pokemon) AS INTEGER) AS newest_catalog,
  (SELECT COUNT(*) FROM pokemon WHERE image_status = 'cached') AS images,
  CAST((SELECT COALESCE(SUM(id), 0) FROM pokemon WHERE image_status = 'cached') AS INTEGER) AS image_ids;

-- name: ListChatbotPokemon :many
SELECT p.id, p.name, p.types, p.image_status, CAST(COALESCE(d.payload, '') AS TEXT) AS payload
FROM pokemon p LEFT JOIN pokemon_detail d ON d.pokemon_id = p.id
WHERE p.position >= 0 ORDER BY p.position;

-- name: GetChatbotReply :one
-- The stored answer of a message, unless it is older than the given time.
SELECT response FROM chatbot_replies
WHERE user_id = sqlc.arg(user_id) AND message_id = sqlc.arg(message_id) AND created_at > sqlc.arg(after);

-- name: SaveChatbotReply :exec
-- Only called when GetChatbotReply found nothing: a row in the way is an expired one.
INSERT INTO chatbot_replies (user_id, message_id, response, created_at) VALUES (?, ?, ?, ?)
ON CONFLICT (user_id, message_id) DO UPDATE SET response = excluded.response, created_at = excluded.created_at;

-- name: DeleteChatbotReplies :execrows
DELETE FROM chatbot_replies WHERE created_at <= ?;

-- name: CountChatbotIntents :many
-- From the chatbot_asked events: they carry the intent and nothing of the question.
SELECT CAST(COALESCE(json_extract(properties, '$.intent'), '') AS TEXT) AS intent,
  CAST(SUM(CASE WHEN occurred_at >= sqlc.arg(day_since) THEN 1 ELSE 0 END) AS INTEGER) AS day_count,
  COUNT(*) AS week_count
FROM events
WHERE name = 'chatbot_asked' AND occurred_at >= sqlc.arg(week_since)
GROUP BY 1
ORDER BY week_count DESC, intent;
