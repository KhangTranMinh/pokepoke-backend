package admin

import (
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/logbuf"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/jobstatus"
)

func TestAgo(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		t    time.Time
		want string
	}{
		{"zero time", time.Time{}, "-"},
		{"now", now, "just now"},
		{"seconds ago", now.Add(-42 * time.Second), "42 s ago"},
		{"minutes ago", now.Add(-3*time.Minute - 10*time.Second), "3 min ago"},
		{"hours ago", now.Add(-47 * time.Hour), "47 h ago"},
		{"days ago", now.Add(-10 * 24 * time.Hour), "10 days ago"},
		{"future", now.Add(12 * time.Minute), "in 12 min"},
		{"far future", now.Add(72 * time.Hour), "in 3 days"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ago(now, tt.t); got != tt.want {
				t.Fatalf("ago = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestHumanDuration(t *testing.T) {
	tests := []struct {
		d    time.Duration
		want string
	}{
		{0, "0s"},
		{640 * time.Millisecond, "640ms"},
		{2300 * time.Millisecond, "2.3s"},
		{59960 * time.Millisecond, "1 min"},
		{5 * time.Minute, "5 min"},
		{95 * time.Second, "1 min 35 s"},
		{90*time.Minute + 2*time.Second, "1 h 30 min"},
		{12 * time.Hour, "12 h"},
		{24 * time.Hour, "1 day"},
		{51*time.Hour + 20*time.Minute, "2 days 3 h"},
		{48*time.Hour + 5*time.Minute, "2 days 5 min"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			if got := humanDuration(tt.d); got != tt.want {
				t.Fatalf("humanDuration(%v) = %q, want %q", tt.d, got, tt.want)
			}
		})
	}
}

func TestMoments(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	if m := newMoment(now, msTime(0)); !m.Zero || absTime(time.Time{}) != "-" {
		t.Errorf("zero moment = %+v", m)
	}
	m := newMoment(now, msTime(now.Add(-time.Hour).UnixMilli()))
	if m.Rel != "1 h ago" || m.Abs != "2026-12-15 09:00:00 UTC" || m.ISO != "2026-12-15T09:00:00Z" {
		t.Errorf("moment = %+v", m)
	}
	if got := nextMoment(now, now.Add(-time.Minute)).Rel; got != "due now" {
		t.Errorf("past next run = %q", got)
	}
	if got := nextMoment(now, now.Add(time.Hour)).Rel; got != "in 1 h" {
		t.Errorf("future next run = %q", got)
	}
	if !nextMoment(now, time.Time{}).Zero {
		t.Error("unknown next run is not zero")
	}
}

func TestPills(t *testing.T) {
	tests := []struct {
		name string
		got  pill
		want pill
	}{
		{"running wins over error", jobPill(jobstatus.Job{Running: true, LastError: "x"}), pill{"running", "info"}},
		{"failed job", jobPill(jobstatus.Job{Runs: 1, LastError: "x"}), pill{"error", "bad"}},
		{"idle job", jobPill(jobstatus.Job{Runs: 1}), pill{"idle", "ok"}},
		{"new job", jobPill(jobstatus.Job{}), pill{"not run yet", "neutral"}},
		{"pending push", pushPill(db.PushPending), pill{"pending", "warn"}},
		{"unknown push", pushPill("other"), pill{"other", "neutral"}},
		{"warn level", levelPill("WARN"), pill{"WARN", "warn"}},
		{"debug level", levelPill("DEBUG"), pill{"DEBUG", "neutral"}},
		{"yes", yesNoPill(true), pill{"yes", "ok"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Fatalf("pill = %+v, want %+v", tt.got, tt.want)
			}
		})
	}
}

func TestSummariseAndSuccessRate(t *testing.T) {
	totals, shares := summarise([]db.BreakdownRow{
		{Platform: "android", Active1d: 1, Active7d: 2, Active30d: 2},
		{Platform: "android", Active30d: 1},
		{Platform: "ios", Active1d: 1, Active7d: 1, Active30d: 1},
	})
	if totals != (activeTotals{2, 3, 4}) {
		t.Errorf("totals = %+v", totals)
	}
	if len(shares) != 2 || shares[0] != (share{"android", 3, 75}) || shares[1] != (share{"ios", 1, 25}) {
		t.Errorf("shares = %+v", shares)
	}
	if _, s := summarise(nil); len(s) != 0 {
		t.Errorf("shares of nothing = %+v", s)
	}
	for got, want := range map[string]string{successRate(0, 0): "-", successRate(1, 0): "100%", successRate(999, 1): "99%", successRate(0, 2): "0%"} {
		if got != want {
			t.Errorf("rate = %q, want %q", got, want)
		}
	}
}

func TestJobHelp_KnowsEveryJobTheServerRegisters(t *testing.T) {
	for _, n := range []string{"catalog sync", "detail warmup", "image cache", "quiz silhouettes", "daily cleanup", "push random-pokemon-dev"} {
		if h := jobHelp(n); h == "Background task." {
			t.Errorf("no description for %q", n)
		}
	}
	if jobHelp("mystery") != "Background task." {
		t.Error("no fallback description")
	}
}

func TestPages_DescribeEveryColumnAndMetric(t *testing.T) {
	e := newEnv(t)
	e.seed(t)
	slog.New(logbuf.NewHandler(slog.NewJSONHandler(io.Discard, nil), e.logs)).Warn("hello", "requestId", "req-1")
	c := e.login(t)
	pages := map[string][]string{
		"/admin":         {"jobs"},
		"/admin/devices": {"breakdown", "installations"},
		"/admin/push":    {"topics", "sends"},
		"/admin/logs":    {"logs"},
		"/admin/users":   {"favourites"},
		"/admin/traffic": {"routes"},
	}
	for path, tables := range pages {
		body := e.get(t, c, path)
		mustContain(t, body, `class="subtitle"`, `class="section-intro"`)
		if n := strings.Count(body, "What do these columns mean?"); n != len(tables) {
			t.Errorf("%s: %d legends, want %d", path, n, len(tables))
		}
		for _, table := range tables {
			for _, col := range columns(table) {
				if col.Help == "" || !strings.Contains(body, ">"+col.Name+"</th>") || !strings.Contains(body, "<dt>"+col.Name+"</dt>") {
					t.Errorf("%s: column %q of %s is not described", path, col.Name, table)
				}
			}
		}
		if k, h := strings.Count(body, `class="value`), strings.Count(body, `class="help"`); k != h {
			t.Errorf("%s: %d metric values but %d descriptions", path, k, h)
		}
		if foreignScript(body) {
			t.Errorf("%s: the only script is the dashboard's own file", path)
		}
	}
}

func TestLogs_DetailCanBeClosedAndRequestIDsAreLinks(t *testing.T) {
	e := newEnv(t)
	slog.New(logbuf.NewHandler(slog.NewJSONHandler(io.Discard, nil), e.logs)).Info("hello", "requestId", "req-1")
	c := e.login(t)
	mustContain(t, e.get(t, c, "/admin/logs?id=1"), `href="/admin/logs" data-close>Close</a>`, `href="/admin/logs?requestId=req-1"`, "selected")
	mustContain(t, e.get(t, c, "/admin/logs?id=1&q=hello"), `href="/admin/logs?q=hello" data-close>Close</a>`)
}
