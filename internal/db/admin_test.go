package db

import (
	"testing"
	"time"
)

func TestAdminCatalogStats_EmptyThenSynced(t *testing.T) {
	d := openMigrated(t)
	got, err := d.AdminCatalogStats(t.Context())
	if err != nil || got != (CatalogStats{}) {
		t.Fatalf("empty = %+v, %v", got, err)
	}
	if err := d.ApplyCatalog(t.Context(), []CatalogItem{{ID: 1, Name: "a"}, {ID: 2, Name: "b"}, {ID: 3, Name: "c"}}, 5000); err != nil {
		t.Fatal(err)
	}
	if err := d.SetImageStatus(t.Context(), 1, "cached"); err != nil {
		t.Fatal(err)
	}
	if err := d.SetImageStatus(t.Context(), 2, "missing"); err != nil {
		t.Fatal(err)
	}
	got, err = d.AdminCatalogStats(t.Context())
	want := CatalogStats{Pokemon: 3, SyncedAtMillis: 5000, ImagesCached: 1, ImagesPending: 1, ImagesMissing: 1}
	if err != nil || got != want {
		t.Fatalf("got %+v, %v; want %+v", got, err, want)
	}
}

func TestInstallationQueries_CountBreakdownListAndFilter(t *testing.T) {
	d := openMigrated(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	ms := func(ago time.Duration) int64 { return now.Add(-ago).UnixMilli() }
	in := func(id, platform, flavor string) Installation {
		return Installation{ID: id, Platform: platform, Flavor: flavor, AppVersion: "1.0", BuildNumber: 1, OSVersion: "o", DeviceModel: "m", Locale: "en"}
	}
	for _, c := range []struct {
		in  Installation
		ago time.Duration
	}{
		{in("a", "android", "dev"), time.Hour},
		{in("b", "android", "dev"), 3 * 24 * time.Hour},
		{in("c", "ios", "prod"), 20 * 24 * time.Hour},
		{in("d", "ios", "prod"), 40 * 24 * time.Hour}, // outside 30 days
	} {
		if err := d.UpsertInstallation(ctx, c.in, ms(c.ago)); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := d.CountActiveInstallations(ctx, ms(24*time.Hour)); err != nil || n != 1 {
		t.Fatalf("24h = %d, %v", n, err)
	}
	if n, _ := d.CountActiveInstallations(ctx, ms(7*24*time.Hour)); n != 2 {
		t.Fatalf("7d = %d", n)
	}
	rows, err := d.InstallationBreakdown(ctx, now)
	want := []BreakdownRow{
		{"android", "dev", "1.0", 1, 2, 2},
		{"ios", "prod", "1.0", 0, 0, 1},
	}
	if err != nil || len(rows) != 2 || rows[0] != want[0] || rows[1] != want[1] {
		t.Fatalf("breakdown = %+v, %v", rows, err)
	}
	list, total, err := d.ListInstallations(ctx, "", "", 2, 0)
	if err != nil || total != 4 || len(list) != 2 || list[0].ID != "a" || list[1].ID != "b" {
		t.Fatalf("page 1 = %+v total %d, %v", list, total, err)
	}
	list, _, _ = d.ListInstallations(ctx, "", "", 2, 2)
	if len(list) != 2 || list[0].ID != "c" {
		t.Fatalf("page 2 = %+v", list)
	}
	list, total, _ = d.ListInstallations(ctx, "ios", "", 10, 0)
	if total != 2 || len(list) != 2 || list[0].Platform != "ios" {
		t.Fatalf("ios = %+v total %d", list, total)
	}
	if list, total, _ = d.ListInstallations(ctx, "ios", "dev", 10, 0); total != 0 || len(list) != 0 {
		t.Fatalf("ios+dev = %+v total %d", list, total)
	}
}

func TestPushQueries_ListCountAndLast(t *testing.T) {
	d := openMigrated(t)
	ctx := t.Context()
	if err := d.ApplyCatalog(ctx, []CatalogItem{{ID: 25, Name: "pikachu"}}, 1); err != nil {
		t.Fatal(err)
	}
	for _, s := range []struct {
		topic  string
		slot   int64
		status string
	}{
		{"t1", 1000, PushSent}, {"t1", 2000, PushFailed}, {"t2", 1500, PushSent}, {"t2", 2500, PushPending},
	} {
		if _, err := d.BeginPushSend(ctx, s.topic, s.slot, 25, 1); err != nil {
			t.Fatal(err)
		}
		if s.status != PushPending {
			mid := ""
			if s.status == PushSent {
				mid = "m"
			}
			if err := d.FinishPushSend(ctx, s.topic, s.slot, s.status, mid, 2); err != nil {
				t.Fatal(err)
			}
		}
	}
	all, total, err := d.ListPushSends(ctx, "", "", 10, 0)
	if err != nil || total != 4 || len(all) != 4 || all[0].SlotAt != 2500 || all[0].PokemonName != "pikachu" {
		t.Fatalf("all = %+v total %d, %v", all, total, err)
	}
	if sent, total, _ := d.ListPushSends(ctx, "t1", PushSent, 10, 0); total != 1 || len(sent) != 1 || sent[0].MessageID != "m" {
		t.Fatalf("t1 sent = %+v total %d", sent, total)
	}
	c, err := d.PushCountsSince(ctx, 1200)
	if err != nil || c != (PushCounts{Sent: 1, Failed: 1, Pending: 1}) {
		t.Fatalf("counts = %+v, %v", c, err)
	}
	last, err := d.LastPushSends(ctx)
	if err != nil || len(last) != 2 || last["t1"] != (LastPushSend{SlotAt: 2000, Status: PushFailed}) || last["t2"] != (LastPushSend{SlotAt: 2500, Status: PushPending}) {
		t.Fatalf("last = %+v, %v", last, err)
	}
}
