-- name: InsertPushSend :execrows
-- A duplicate (topic, slot_at) means the slot was already handled: 0 rows.
INSERT INTO push_sends (topic, slot_at, pokemon_id, status, created_at, updated_at)
VALUES (?, ?, ?, 'pending', ?, ?)
ON CONFLICT (topic, slot_at) DO NOTHING;

-- name: FinishPushSend :exec
UPDATE push_sends SET status = ?, message_id = ?, updated_at = ? WHERE topic = ? AND slot_at = ?;

-- name: PickRandomPokemon :one
-- A random visible pokemon that is not among the 50 most recent sends of the topic.
SELECT id, name, image_status FROM pokemon
WHERE position >= 0
  AND id NOT IN (SELECT pokemon_id FROM push_sends WHERE topic = ? ORDER BY slot_at DESC LIMIT 50)
ORDER BY RANDOM() LIMIT 1;

-- name: PickAnyPokemon :one
-- Fallback when the whole visible catalog is among the recent sends.
SELECT id, name, image_status FROM pokemon WHERE position >= 0 ORDER BY RANDOM() LIMIT 1;

-- name: DeletePushSendsBefore :execrows
DELETE FROM push_sends WHERE slot_at < ?;
