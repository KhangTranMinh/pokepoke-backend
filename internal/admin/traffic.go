package admin

// Trang /admin/traffic: trình bày số liệu do internal/admin/traffic thu thập.

import (
	"fmt"
	"net/http"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/traffic"
)

type routeRow struct {
	traffic.Route
	ErrPct string
	Bad    bool // 5xx above 1%
}

type trafficData struct {
	traffic.Snapshot
	Rate5xx, Rate4xx string
	Bad5xx           bool
	Peak             int64
	Chart            []chartBar
	Rows             []routeRow
}

// badRate reports a 5xx share above 1%.
func badRate(n, total int64) bool { return n*100 > total }

// ratePct formats n of total with one decimal; a non-zero value never reads 0%.
func ratePct(n, total int64) string {
	if total == 0 {
		return "-"
	}
	p := float64(n) * 100 / float64(total)
	if n > 0 && p < 0.1 {
		return "<0.1%"
	}
	return fmt.Sprintf("%.1f%%", p)
}

func (h *Handler) traffic(w http.ResponseWriter, r *http.Request) {
	s := h.cfg.Traffic.Snapshot()
	d := trafficData{
		Snapshot: s,
		Rate5xx:  ratePct(s.Total.C5xx, s.Total.Count),
		Rate4xx:  ratePct(s.Total.C4xx, s.Total.Count),
		Bad5xx:   badRate(s.Total.C5xx, s.Total.Count),
	}
	for _, hr := range s.Hourly {
		d.Peak = max(d.Peak, hr.Count)
	}
	for _, hr := range s.Hourly {
		b := chartBar{
			Title: fmt.Sprintf("%s–%s UTC: %d requests, %d 4xx, %d 5xx", hr.Start.Format("Jan 2 15:00"), hr.Start.Add(time.Hour).Format("15:00"), hr.Count, hr.C4xx, hr.C5xx),
			Pct:   percentOf(hr.Count, d.Peak), BadPct: percentOf(hr.C5xx, hr.Count),
		}
		if hr.Start.Hour()%3 == 0 {
			b.Label = hr.Start.Format("15:00")
		}
		d.Chart = append(d.Chart, b)
	}
	for _, rt := range s.Routes {
		d.Rows = append(d.Rows, routeRow{Route: rt, ErrPct: ratePct(rt.C5xx, rt.Count), Bad: badRate(rt.C5xx, rt.Count)})
	}
	h.render(w, r, http.StatusOK, "traffic", h.page(r, "traffic", d))
}
