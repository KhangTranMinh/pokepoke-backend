package db

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
)

func TestChatbotCatalog_SignatureChangesWithData(t *testing.T) {
	ctx := context.Background()
	d := openMigrated(t)
	sig := func() ChatbotSignature {
		t.Helper()
		s, err := d.ChatbotSignature(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	empty := sig()
	if err := d.ApplyCatalog(ctx, []CatalogItem{{ID: 25, Name: "pikachu"}, {ID: 1, Name: "bulbasaur"}}, 10); err != nil {
		t.Fatal(err)
	}
	synced := sig()
	if err := d.SaveDetail(ctx, 25, `{"id":25}`, 20, `["electric"]`); err != nil {
		t.Fatal(err)
	}
	detailed := sig()
	if err := d.SetImageStatus(ctx, 25, "cached"); err != nil {
		t.Fatal(err)
	}
	pictured := sig()
	if empty == synced || synced == detailed || detailed == pictured || pictured != sig() {
		t.Fatalf("signatures: %+v %+v %+v %+v", empty, synced, detailed, pictured)
	}

	rows, err := d.ChatbotCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Name != "pikachu" || rows[0].Payload != `{"id":25}` || rows[0].Types != `["electric"]` ||
		rows[0].ImageStatus != "cached" || rows[1].Payload != "" {
		t.Fatalf("rows: %+v", rows)
	}
}

func TestChatbotReplies_StoredPerUserUntilExpired(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, filepath.Join(t.TempDir(), "replies.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"u1", "u2"} {
		if _, err := d.Write.ExecContext(ctx, `INSERT INTO users (id, email, display_name, created_at) VALUES (?, ?, 'n', 1)`, u, u+"@x.test"); err != nil {
			t.Fatal(err)
		}
	}
	save := func(user, response string, at int64) {
		t.Helper()
		if err := d.InTx(ctx, func(tx *sql.Tx) error { return SaveChatbotReplyTx(ctx, tx, user, "m", response, at) }); err != nil {
			t.Fatal(err)
		}
	}
	save("u1", "old", 10)
	save("u2", "other", 30)
	if s, ok, err := d.ChatbotReply(ctx, "u1", "m", 9); err != nil || !ok || s != "old" {
		t.Fatal(s, ok, err)
	}
	if _, ok, err := d.ChatbotReply(ctx, "u1", "m", 10); err != nil || ok {
		t.Fatal("expired reply read", ok, err)
	}
	save("u1", "new", 20) // replaces the expired one
	if err := d.InTx(ctx, func(tx *sql.Tx) error {
		s, ok, err := ChatbotReplyTx(ctx, tx, "u1", "m", 10)
		if !ok || s != "new" {
			t.Error(s, ok)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := d.DeleteChatbotReplies(ctx, 20); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	// The counts come from the events.
	for i, at := range []int64{100, 200, 200} {
		e := Event{ID: fmt.Sprint(i), Name: "chatbot_asked", Source: "server", Properties: `{"intent":"stats"}`, OccurredAt: at, ReceivedAt: at}
		if err := d.InTx(ctx, func(tx *sql.Tx) error { _, err := InsertEventTx(ctx, tx, e); return err }); err != nil {
			t.Fatal(err)
		}
	}
	counts, err := d.ChatbotIntentCounts(ctx, 150, 50)
	if err != nil || len(counts) != 1 || counts[0] != (ChatbotIntentCount{Intent: "stats", Day: 2, Week: 3}) {
		t.Fatal(counts, err)
	}
	_ = d.Close()
	if _, _, err := d.ChatbotReply(ctx, "u1", "m", 0); err == nil {
		t.Error("no error from a closed database")
	}
	if _, err := d.DeleteChatbotReplies(ctx, 0); err == nil {
		t.Error("no error from a closed database")
	}
	if _, err := d.ChatbotIntentCounts(ctx, 0, 0); err == nil {
		t.Error("no error from a closed database")
	}
}
