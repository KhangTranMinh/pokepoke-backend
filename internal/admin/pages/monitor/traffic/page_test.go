package traffic_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
)

func TestTraffic_ShowsRoutesChartAndExcludesTheDashboard(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	server.MustContain(t, e.Get(t, c, "/admin/monitor/traffic"), "No requests yet.", "counting since")

	e.Do(http.MethodGet, "/health/live", nil)
	e.Do(http.MethodGet, "/nope", nil)
	e.Reqs.Record("GET /v1/pokemon", http.StatusInternalServerError, 40*time.Millisecond)
	body := e.Get(t, c, "/admin/monitor/traffic")
	server.MustContain(t, body, "GET /health/live", "(unmatched)", "GET /v1/pokemon", `class="pill bad">100.0%`, "≤ 50 ms",
		"Dec 15 10:00–11:00 UTC: 3 requests, 1 4xx, 1 5xx", `class="col-bad"`, "Peak: 3 requests")
	if strings.Contains(body, "GET /admin") {
		t.Error("the dashboard's own requests are counted")
	}
	e.Clk.Advance(25 * time.Hour)
	c = e.Login(t)
	if strings.Contains(e.Get(t, c, "/admin/monitor/traffic"), "counting since") {
		t.Error("partial note after 24 hours")
	}
}
