package logs_test

import (
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/logbuf"
)

func TestLogs_ShowNewestFirstAndFilter(t *testing.T) {
	e := server.NewEnv(t)
	log := slog.New(logbuf.NewHandler(slog.NewJSONHandler(io.Discard, nil), e.Logs))
	log.Info("first line", "requestId", "req-a")
	log.Warn("second line", "requestId", "req-b")
	log.Error("third line <b>bold</b>", "requestId", "req-a")
	c := e.Login(t)
	body := e.Get(t, c, "/admin/monitor/logs")
	if i, j := strings.Index(body, "third line"), strings.Index(body, "first line"); i < 0 || j < 0 || i > j {
		t.Error("log is not newest first")
	}
	if strings.Contains(body, "<b>bold</b>") {
		t.Error("log message is not HTML-escaped")
	}
	warn := e.Get(t, c, "/admin/monitor/logs?level=WARN")
	if strings.Contains(warn, "first line") || !strings.Contains(warn, "second line") || !strings.Contains(warn, "third line") {
		t.Error("level filter is wrong")
	}
	byReq := e.Get(t, c, "/admin/monitor/logs?requestId=req-b")
	if !strings.Contains(byReq, "second line") || strings.Contains(byReq, "third line") {
		t.Error("request id filter is wrong")
	}
	bySub := e.Get(t, c, "/admin/monitor/logs?q=FIRST")
	if !strings.Contains(bySub, "first line") || strings.Contains(bySub, "second line") {
		t.Error("substring filter is wrong")
	}
}

func TestLogs_DetailShowsTheFullJSONLine(t *testing.T) {
	e := server.NewEnv(t)
	slog.New(logbuf.NewHandler(slog.NewJSONHandler(io.Discard, nil), e.Logs)).Info("needle", "answer", 42)
	c := e.Login(t)
	list := e.Get(t, c, "/admin/monitor/logs?q=needle")
	if !strings.Contains(list, `href="/admin/monitor/logs?id=1&amp;q=needle"`) {
		t.Fatalf("no detail link in %s", list)
	}
	detail := e.Get(t, c, "/admin/monitor/logs?id=1&q=needle")
	server.MustContain(t, detail, "Line 1", "&#34;answer&#34;: 42", "&#34;msg&#34;: &#34;needle&#34;")
	// An id that is gone or junk shows no detail and does not fail.
	if strings.Contains(e.Get(t, c, "/admin/monitor/logs?id=999999"), "Line 999999") {
		t.Error("detail for a missing line")
	}
	e.Get(t, c, "/admin/monitor/logs?id=abc")
}

func TestLogs_ShowTheDashboardsOwnLoginEventsWithoutAnyPassword(t *testing.T) {
	e := server.NewEnv(t)
	e.Do(http.MethodPost, "/admin/login", server.Creds("someone", "hunter2-wrong"))
	e.Do(http.MethodPost, "/admin/login", server.Creds("admin", server.TestPass), server.IP("198.51.100.8"))
	c := e.Login(t)
	_ = c
	body := e.Get(t, e.Login2(t), "/admin/monitor/logs")
	server.MustContain(t, body, "admin login failed", "admin login ok")
	for _, secret := range []string{"hunter2-wrong", server.TestPass, "someone", e.Cfg.PasswordHash} {
		if strings.Contains(body, secret) || strings.Contains(e.Stdout.String(), secret) {
			t.Errorf("a secret leaked into the logs: %q", secret)
		}
	}
}

func TestLogs_DetailCanBeClosedAndRequestIDsAreLinks(t *testing.T) {
	e := server.NewEnv(t)
	slog.New(logbuf.NewHandler(slog.NewJSONHandler(io.Discard, nil), e.Logs)).Info("hello", "requestId", "req-1")
	c := e.Login(t)
	server.MustContain(t, e.Get(t, c, "/admin/monitor/logs?id=1"), `href="/admin/monitor/logs" data-close>Close</a>`, `href="/admin/monitor/logs?requestId=req-1"`, "selected")
	server.MustContain(t, e.Get(t, c, "/admin/monitor/logs?id=1&q=hello"), `href="/admin/monitor/logs?q=hello" data-close>Close</a>`)
}
