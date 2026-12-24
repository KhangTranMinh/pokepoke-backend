package db

import "testing"

func TestPush_PickAndRecordSends(t *testing.T) {
	d := openMigrated(t)
	ctx := t.Context()
	if _, ok, err := d.PickPushPokemon(ctx, "t"); err != nil || ok {
		t.Fatalf("empty catalog: ok=%v err=%v", ok, err)
	}
	if err := d.ApplyCatalog(ctx, []CatalogItem{{1, "a"}, {2, "b"}}, 1); err != nil {
		t.Fatal(err)
	}
	p, ok, err := d.PickPushPokemon(ctx, "t")
	if err != nil || !ok || p.Name == "" || p.ImageStatus != "pending" {
		t.Fatalf("pick = %+v ok=%v err=%v", p, ok, err)
	}

	created, err := d.BeginPushSend(ctx, "t", 1000, p.ID, 5)
	if err != nil || !created {
		t.Fatalf("first insert: created=%v err=%v", created, err)
	}
	if created, err = d.BeginPushSend(ctx, "t", 1000, p.ID, 6); err != nil || created {
		t.Fatalf("duplicate (topic, slot) must report not created: created=%v err=%v", created, err)
	}
	// The recent send is excluded while another item exists.
	for range 10 {
		q, _, _ := d.PickPushPokemon(ctx, "t")
		if q.ID == p.ID {
			t.Fatalf("picked the recently sent pokemon %d", q.ID)
		}
	}
	if err := d.FinishPushSend(ctx, "t", 1000, PushSent, "projects/p/messages/1", 7); err != nil {
		t.Fatal(err)
	}
	var status, mid string
	var updated int64
	if err := d.Read.QueryRowContext(ctx, `SELECT status, message_id, updated_at FROM push_sends`).Scan(&status, &mid, &updated); err != nil {
		t.Fatal(err)
	}
	if status != PushSent || mid != "projects/p/messages/1" || updated != 7 {
		t.Errorf("row = %s %s %d", status, mid, updated)
	}
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO push_sends (topic, slot_at, pokemon_id, status, created_at, updated_at) VALUES ('t', 1, 1, 'bogus', 1, 1)`); err == nil {
		t.Error("status CHECK must reject unknown values")
	}
	if n, err := d.DeletePushSendsBefore(ctx, 2000); err != nil || n != 1 {
		t.Errorf("deleted %d, err %v", n, err)
	}
}
