-- +goose Up
-- The chatbot is called chatbot everywhere (docs/api.md §17): table, event,
-- screen, deeplink and credit reason. What is stored under the old names follows.
ALTER TABLE chat_replies RENAME TO chatbot_replies;
DROP INDEX chat_replies_created;
CREATE INDEX chatbot_replies_created ON chatbot_replies(created_at);

UPDATE credit_entries SET reason = 'chatbot_question' WHERE reason = 'chat_question';
UPDATE credit_entries SET idempotency_key = 'chatbot:' || substr(idempotency_key, 6) WHERE idempotency_key LIKE 'chat:%';

UPDATE events SET name = 'chatbot_asked' WHERE name = 'chat_asked';
UPDATE events SET properties = json_set(properties, '$.screen', 'chatbot')
WHERE name = 'screen_viewed' AND json_extract(properties, '$.screen') = 'chat';

UPDATE campaigns SET link = 'chatbot' WHERE link = 'chat';
UPDATE campaigns SET trigger_event = 'chatbot_asked' WHERE trigger_event = 'chat_asked';
UPDATE campaigns SET trigger_event = 'screen:chatbot' WHERE trigger_event = 'screen:chat';
UPDATE campaigns SET goal_event = 'chatbot_asked' WHERE goal_event = 'chat_asked';
UPDATE campaigns SET goal_event = 'screen:chatbot' WHERE goal_event = 'screen:chat';
-- Definitions are compact JSON written by Go; the quotes keep names apart.
UPDATE segments SET definition =
  replace(replace(definition, '"event":"chat_asked"', '"event":"chatbot_asked"'), '"event":"screen:chat"', '"event":"screen:chatbot"');
UPDATE segment_history SET
  old_value = replace(replace(old_value, '"event":"chat_asked"', '"event":"chatbot_asked"'), '"event":"screen:chat"', '"event":"screen:chatbot"'),
  new_value = replace(replace(new_value, '"event":"chat_asked"', '"event":"chatbot_asked"'), '"event":"screen:chat"', '"event":"screen:chatbot"');

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
