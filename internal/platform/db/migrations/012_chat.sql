-- +goose Up
-- Chatbot (docs/api.md §17, docs/plan.md §13.2): the answers already given, so
-- a message sent again is neither charged nor answered twice. The question
-- itself is never stored. Rows live 24 hours. Older binaries ignore the table.
CREATE TABLE chat_replies (
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  message_id TEXT NOT NULL,                                     -- UUID chosen by the app, lower case
  response   TEXT NOT NULL,                                     -- JSON as sent to the app
  created_at INTEGER NOT NULL,                                  -- epoch millis
  PRIMARY KEY (user_id, message_id)
);
CREATE INDEX chat_replies_created ON chat_replies(created_at);

-- +goose Down
-- Forward-only (docs/plan.md §4): rollback is a binary rollback, never a schema one.
SELECT 1;
