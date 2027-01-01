package overview_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/seed"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/machine"
)

func TestOverview_ShowsServerCatalogDevicesPushAndJobs(t *testing.T) {
	e := server.NewEnv(t)
	seed.Activity(t, e)
	c := e.Login(t)
	body := e.Get(t, c, "/admin/monitor/overview")
	server.MustContain(t, body,
		"Overview", "abc1234", "dev", "1 h 30 min", // version, env, uptime (seed advances the clock 2s)
		"ready", // /health/ready
		"Pokémon", "Images cached", "http-equiv=\"refresh\" content=\"30\"",
		"catalog sync", "push random-pokemon-dev", "fcm exploded", "2026-12-15 12:00:00 UTC",
		"Active devices, 24 hours", "Push sent, 24 hours",
	)
	if strings.Contains(body, ">not ready<") {
		t.Error("catalog was synced but the page says not ready")
	}
}

func TestOverview_NotReadyBeforeTheFirstSync(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	server.MustContain(t, e.Get(t, c, "/admin/monitor/overview"), "not ready", "No jobs registered")
}

func TestOverview_NavigationAndLogoutFormAreProtected(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	body := e.Get(t, c, "/admin/monitor/overview")
	server.MustContain(t, body, `href="/admin/operations"`, `href="/admin/monitor/push"`, `href="/admin/monitor/logs"`, `<form method="post" action="/admin/logout"`)
	if strings.Contains(body, `href="/admin/logout"`) {
		t.Error("logout must be a POST form, not a link")
	}
}

func TestOverview_ShowsTheAppVersionGate(t *testing.T) {
	e := server.NewEnv(t)
	seed.App(t, e, appconfig.Android, appconfig.Settings{MinVersion: "1.6.0", LatestVersion: "1.7.0", UpdateURL: "https://example.com/store"})
	body := e.Get(t, e.Login(t), "/admin/monitor/overview")
	server.MustContain(t, body, "Minimum version, android", ">1.6.0<", ">1.7.0<", "https://example.com/store",
		"Minimum version, ios", ">0.0.0<", "not set")
}

func TestOverview_MachineSection(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	server.MustContain(t, e.Get(t, c, "/admin/monitor/overview"), "<h2>Machine</h2>", "not configured", "unknown")

	now := e.Clk.Now()
	const mib = 1 << 20
	e.Host.Info = machine.Info{
		HeapInUse: 12 * mib, Sys: 30 * mib, RSS: 45 * mib, Goroutines: 17, NumGC: 4,
		MemTotal: 1000 * mib, MemAvailable: 100 * mib, DiskTotal: 1000 * mib, DiskFree: 30 * mib,
		Backup: machine.Backup{Configured: true, File: "prod-2026-12-15.db.gz", SizeBytes: 2 * mib, FinishedAt: now.Add(-30 * time.Hour)},
	}
	server.MustContain(t, e.Get(t, c, "/admin/monitor/overview"), "12.0 MiB", "45.0 MiB", "10% free of 1000.0 MiB", "low memory", "3% free of",
		"almost full", "prod-2026-12-15.db.gz", "2.0 MiB", `class="pill warn">late`, "30 h ago")

	e.Host.Info.Backup = machine.Backup{Configured: true, Error: "No status file yet: run the backup."}
	server.MustContain(t, e.Get(t, c, "/admin/monitor/overview"), "No status file yet", `class="pill bad">unknown`)
}

func TestPages_ShowALoadErrorBannerWhenTheDatabaseFails(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	_ = e.DB.Close()
	rec := e.Do(http.MethodGet, "/admin/monitor/overview", nil, server.Cookie(c))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want the page to still render", rec.Code)
	}
	server.MustContain(t, rec.Body.String(), "Could not load:")
	if strings.Contains(rec.Body.String(), "sql:") {
		t.Error("raw database error shown to the browser")
	}
}
