package devices_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/seed"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

func TestDevices_ShowsCountsTableAndEscapesValues(t *testing.T) {
	e := server.NewEnv(t)
	seed.Activity(t, e)
	c := e.Login(t)
	body := e.Get(t, c, "/admin/operations/devices")
	server.MustContain(t, body, "Pixel 9", "Android 15", "1.2.0 (12)", "Galaxy S", "iOS 19", "&lt;script&gt;alert(1)&lt;/script&gt;")
	if strings.Contains(body, "<script>alert(1)") {
		t.Fatal("device model is not HTML-escaped")
	}
	for _, leak := range []string{"@", "user_id", "userId"} {
		if strings.Contains(body, leak) {
			t.Errorf("devices page leaks %q", leak)
		}
	}
	// android/dev 1.2.0: 1 in 24h, 1 in 7d, 2 in 30d.
	server.MustContain(t, body, "<td>android</td><td>dev</td><td>1.2.0</td><td>1</td><td>1</td><td>2</td>")
}

func TestDevices_MarksInstallationsBelowTheMinimum(t *testing.T) {
	const marker = ">below min</span>"
	e := server.NewEnv(t)
	seed.App(t, e, appconfig.IOS, appconfig.Settings{MinVersion: "1.2.0"})
	seed.Activity(t, e) // ios 1.1.0, android 1.2.0
	c := e.Login(t)
	if got := strings.Count(e.Get(t, c, "/admin/operations/devices"), marker); got != 1 {
		t.Errorf("marked rows = %d, want 1 (the ios 1.1.0 one)", got)
	}
	if strings.Contains(e.Get(t, c, "/admin/operations/devices?platform=android"), marker) {
		t.Error("android has no minimum but a row is marked")
	}
}

func TestDevices_FiltersByPlatformAndFlavor(t *testing.T) {
	e := server.NewEnv(t)
	seed.Activity(t, e)
	c := e.Login(t)
	ios := e.Get(t, c, "/admin/operations/devices?platform=ios")
	if !strings.Contains(ios, "iOS 19") || strings.Contains(ios, "Pixel 9") {
		t.Error("platform filter does not filter")
	}
	prod := e.Get(t, c, "/admin/operations/devices?flavor=prod")
	if !strings.Contains(prod, "iOS 19") || strings.Contains(prod, "Pixel 9") {
		t.Error("flavor filter does not filter")
	}
	both := e.Get(t, c, "/admin/operations/devices?platform=android&flavor=prod")
	if !strings.Contains(both, "No installations") {
		t.Error("combined filter should be empty")
	}
	// Unknown values are ignored rather than echoed or sent to SQL.
	junk := e.Get(t, c, "/admin/operations/devices?platform=%27%3Bdrop&flavor=zzz")
	if !strings.Contains(junk, "Pixel 9") || strings.Contains(junk, "drop") {
		t.Error("unknown filter value was not ignored")
	}
}

func TestDevices_Pagination(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	now := e.Clk.Now().UnixMilli()
	for i := 0; i < admin.PageSize+5; i++ {
		in := db.Installation{ID: fmt.Sprintf("10000000-0000-4000-8000-%012d", i), Platform: "android", Flavor: "dev", AppVersion: "1.0.0", BuildNumber: 1, OSVersion: "o", DeviceModel: fmt.Sprintf("model-%03d", i), Locale: "en"}
		if err := e.DB.UpsertInstallation(t.Context(), in, now-int64(i)*1000); err != nil {
			t.Fatal(err)
		}
	}
	p1 := e.Get(t, c, "/admin/operations/devices?platform=android")
	server.MustContain(t, p1, "model-000", "Page 1 of 2", "55 rows", `href="/admin/operations/devices?page=2&amp;platform=android"`)
	if strings.Contains(p1, "model-054") {
		t.Error("page 1 shows page 2 rows")
	}
	p2 := e.Get(t, c, "/admin/operations/devices?platform=android&page=2")
	server.MustContain(t, p2, "model-054", "Page 2 of 2", `href="/admin/operations/devices?platform=android"`)
	if strings.Contains(p2, "model-000") {
		t.Error("page 2 shows page 1 rows")
	}
	// A page far past the end and a junk page number do not fail.
	e.Get(t, c, "/admin/operations/devices?page=999")
	server.MustContain(t, e.Get(t, c, "/admin/operations/devices?page=-3"), "Page 1 of")
}
