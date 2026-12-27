package seed

import (
	"fmt"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/push"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Activity adds catalog entries, installations, push sends and job runs.
func Activity(t *testing.T, e *server.Env) {
	t.Helper()
	ctx := t.Context()
	now := e.Clk.Now().UnixMilli()
	if err := e.DB.ApplyCatalog(ctx, []db.CatalogItem{{ID: 1, Name: "bulbasaur"}, {ID: 25, Name: "pikachu"}}, now); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.SetImageStatus(ctx, 1, "cached"); err != nil {
		t.Fatal(err)
	}
	hour := int64(time.Hour / time.Millisecond)
	for _, in := range []db.Installation{
		{ID: "00000000-0000-4000-8000-000000000001", Platform: "android", Flavor: "dev", AppVersion: "1.2.0", BuildNumber: 12, OSVersion: "Android 15", DeviceModel: "Pixel 9", Locale: "en", PushEnabled: true},
		{ID: "00000000-0000-4000-8000-000000000002", Platform: "ios", Flavor: "prod", AppVersion: "1.1.0", BuildNumber: 9, OSVersion: "iOS 19", DeviceModel: "iPhone <script>alert(1)</script>", Locale: "vi"},
	} {
		if err := e.DB.UpsertInstallation(ctx, in, now-2*hour); err != nil {
			t.Fatal(err)
		}
	}
	// An old one (10 days): only in the 30-day column.
	old := db.Installation{ID: "00000000-0000-4000-8000-000000000003", Platform: "android", Flavor: "dev", AppVersion: "1.2.0", BuildNumber: 12, OSVersion: "Android 14", DeviceModel: "Galaxy S", Locale: "en"}
	if err := e.DB.UpsertInstallation(ctx, old, now-10*24*hour); err != nil {
		t.Fatal(err)
	}
	slot := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC).UnixMilli()
	for i, st := range []string{db.PushSent, db.PushFailed} {
		s := slot - int64(i)*12*hour
		if _, err := e.DB.BeginPushSend(ctx, "random-pokemon-dev", s, 25, now); err != nil {
			t.Fatal(err)
		}
		mid := ""
		if st == db.PushSent {
			mid = "projects/p/messages/0:abc"
		}
		if err := e.DB.FinishPushSend(ctx, "random-pokemon-dev", s, st, mid, now); err != nil {
			t.Fatal(err)
		}
	}
	e.Jobs.Start("catalog sync")
	e.Clk.Advance(2 * time.Second)
	e.Jobs.Finish("catalog sync", nil)
	e.Jobs.Start(push.JobName("random-pokemon-dev"))
	e.Jobs.Finish(push.JobName("random-pokemon-dev"), fmt.Errorf("fcm exploded"))
	e.Jobs.SetNext(push.JobName("random-pokemon-dev"), time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC))
}
