package db

import (
	"path/filepath"
	"testing"
)

// What was stored under the name chat must be found under chatbot after 024.
func TestChatbotRenameMigration_StoredNamesFollow(t *testing.T) {
	d, err := Open(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	migrateBefore(t, d, "024")
	campaign := `INSERT INTO campaigns (name, kind, trigger_event, goal_event, category, template, content, link, expiry_seconds,
		created_at, created_by, updated_at, updated_by) VALUES (?, 'behaviour', ?, ?, 'service', 'popup', '{}', ?, 1, 1, 'a', 1, 'a')`
	const old = `{"root":{"items":[{"event":"chat_asked"},{"event":"screen:chat"},{"event":"screen:home"}]}}`
	for _, q := range [][]any{
		{`INSERT INTO users (id, email, display_name, created_at) VALUES ('u', 'u@example.com', 'U', 1)`},
		{`INSERT INTO chat_replies VALUES ('u', 'm', '{}', 1)`},
		{`INSERT INTO credit_entries (user_id, amount, balance_after, reason, idempotency_key, created_at)
			VALUES ('u', -1, 1, 'chat_question', 'chat:m', 1), ('u', 1, 2, 'welcome', 'welcome', 1)`},
		{`INSERT INTO events (id, name, source, properties, occurred_at, received_at) VALUES
			('1', 'chat_asked', 'server', '{"intent":"stats"}', 1, 1),
			('2', 'screen_viewed', 'client', '{"screen":"chat"}', 1, 1),
			('3', 'screen_viewed', 'client', '{"screen":"home"}', 1, 1)`},
		{campaign, "a", "chat_asked", "screen:chat", "chat"},
		{campaign, "b", "screen:chat", "chat_asked", "home"},
		{`INSERT INTO segments (name, definition, created_at, created_by, updated_at, updated_by) VALUES ('s', ?, 1, 'a', 1, 'a')`, old},
		{`INSERT INTO segment_history (segment_id, action, old_name, old_value, new_name, new_value, changed_at, changed_by, request_id)
			VALUES (1, 'create', '', '', 's', ?, 1, 'a', 'r')`, old},
	} {
		if _, err := d.Write.ExecContext(t.Context(), q[0].(string), q[1:]...); err != nil {
			t.Fatal(q[0], err)
		}
	}
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	const now = `{"root":{"items":[{"event":"chatbot_asked"},{"event":"screen:chatbot"},{"event":"screen:home"}]}}`
	for q, want := range map[string]string{
		`SELECT message_id FROM chatbot_replies`: "m",
		`SELECT group_concat(reason || '=' || idempotency_key, ' ') FROM (SELECT * FROM credit_entries ORDER BY id)`:               "chatbot_question=chatbot:m welcome=welcome",
		`SELECT group_concat(name || properties, ' ') FROM (SELECT * FROM events ORDER BY id)`:                                     `chatbot_asked{"intent":"stats"} screen_viewed{"screen":"chatbot"} screen_viewed{"screen":"home"}`,
		`SELECT group_concat(trigger_event || ' ' || goal_event || ' ' || link, ' ') FROM (SELECT * FROM campaigns ORDER BY name)`: "chatbot_asked screen:chatbot chatbot screen:chatbot chatbot_asked home",
		`SELECT definition FROM segments`:       now,
		`SELECT new_value FROM segment_history`: now,
	} {
		var got string
		if err := d.Read.QueryRowContext(t.Context(), q).Scan(&got); err != nil || got != want {
			t.Errorf("%s\n got %s err=%v\nwant %s", q, got, err, want)
		}
	}
}
