package db

import (
	"context"
	"testing"
)

func TestChatCatalog_SignatureChangesWithData(t *testing.T) {
	ctx := context.Background()
	d := openMigrated(t)
	sig := func() ChatSignature {
		t.Helper()
		s, err := d.ChatSignature(ctx)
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

	rows, err := d.ChatCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Name != "pikachu" || rows[0].Payload != `{"id":25}` || rows[0].Types != `["electric"]` ||
		rows[0].ImageStatus != "cached" || rows[1].Payload != "" {
		t.Fatalf("rows: %+v", rows)
	}
}
