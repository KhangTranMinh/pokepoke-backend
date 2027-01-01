package tests_test

import (
	"io"
	"log/slog"
	"maps"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/monitor/logs"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/monitor/overview"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/monitor/push"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/monitor/traffic"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/operations/accounts"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/pages/operations/devices"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/seed"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/logbuf"
)

func TestPages_DescribeEveryColumnAndMetric(t *testing.T) {
	e := server.NewEnv(t)
	seed.Activity(t, e)
	slog.New(logbuf.NewHandler(slog.NewJSONHandler(io.Discard, nil), e.Logs)).Warn("hello", "requestId", "req-1")
	c := e.Login(t)
	columns := map[string][]table.Column{}
	for _, m := range []map[string][]table.Column{overview.Columns(), devices.Columns(), push.Columns(), logs.Columns(), accounts.Columns(), traffic.Columns()} {
		maps.Copy(columns, m)
	}
	pages := map[string][]string{
		"/admin":                    {"jobs"},
		"/admin/operations/devices": {"breakdown", "installations"},
		"/admin/monitor/push":       {"topics", "sends"},
		"/admin/monitor/logs":       {"logs"},
		"/admin/operations/users":   {"favourites"},
		"/admin/monitor/traffic":    {"routes"},
	}
	for path, tables := range pages {
		body := e.Get(t, c, path)
		server.MustContain(t, body, `class="subtitle"`, `class="section-intro"`)
		if n := strings.Count(body, "What do these columns mean?"); n != len(tables) {
			t.Errorf("%s: %d legends, want %d", path, n, len(tables))
		}
		for _, table := range tables {
			for _, col := range columns[table] {
				if col.Help == "" || !strings.Contains(body, ">"+col.Name+"</th>") || !strings.Contains(body, "<dt>"+col.Name+"</dt>") {
					t.Errorf("%s: column %q of %s is not described", path, col.Name, table)
				}
			}
		}
		if k, h := strings.Count(body, `class="value`), strings.Count(body, `class="help"`); k != h {
			t.Errorf("%s: %d metric values but %d descriptions", path, k, h)
		}
		if server.ForeignScript(body) {
			t.Errorf("%s: the only script is the dashboard's own file", path)
		}
	}
}
