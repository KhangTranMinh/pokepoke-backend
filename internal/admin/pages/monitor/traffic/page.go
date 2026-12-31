// Package traffic is the page of the requests of the last 24 hours.
package traffic

import (
	"embed"
	"fmt"
	"net/http"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	recorder "github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/traffic"
)

//go:embed *.html
var files embed.FS

// Traffic is the request statistics (implemented by *traffic.Recorder).
type Traffic interface {
	Snapshot() recorder.Snapshot
}

// Deps is what the page needs.
type Deps struct {
	Traffic Traffic
}

// Page is the Traffic page.
type Page struct {
	*sharedui.Screen
	stats Traffic
}

// NewPage parses the templates of the page.
func NewPage(site *sharedui.Site, d Deps) (*Page, error) {
	screen, err := site.Screen("traffic", files, sharedui.Options{Columns: Columns()})
	if err != nil {
		return nil, err
	}
	return &Page{Screen: screen, stats: d.Traffic}, nil
}

// Routes registers the routes of the page.
func (h *Page) Routes(handle sharedui.Handle) {
	handle("GET "+menu.PathTraffic, h.getPage)
}

type routeRow struct {
	recorder.Route
	ErrPct string
	Bad    bool // 5xx above 1%
}

type trafficData struct {
	recorder.Snapshot
	Rate5xx, Rate4xx string
	Bad5xx           bool
	Peak             int64
	Chart            []widget.ChartBar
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

func (h *Page) getPage(w http.ResponseWriter, r *http.Request) {
	s := h.stats.Snapshot()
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
		b := widget.ChartBar{
			Title: fmt.Sprintf("%s–%s UTC: %d requests, %d 4xx, %d 5xx", hr.Start.Format("Jan 2 15:00"), hr.Start.Add(time.Hour).Format("15:00"), hr.Count, hr.C4xx, hr.C5xx),
			Pct:   widget.PercentOf(hr.Count, d.Peak), BadPct: widget.PercentOf(hr.C5xx, hr.Count),
		}
		if hr.Start.Hour()%3 == 0 {
			b.Label = hr.Start.Format("15:00")
		}
		d.Chart = append(d.Chart, b)
	}
	for _, rt := range s.Routes {
		d.Rows = append(d.Rows, routeRow{Route: rt, ErrPct: ratePct(rt.C5xx, rt.Count), Bad: badRate(rt.C5xx, rt.Count)})
	}
	h.Render(w, r, http.StatusOK, h.View(r, "traffic", d))
}
