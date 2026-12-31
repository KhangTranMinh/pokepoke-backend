// Package devices lists the installations of the app.
package devices

import (
	"context"
	"embed"
	"net/http"
	"net/url"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

//go:embed *.html
var files embed.FS

// Source is the installations the page shows.
type Source interface {
	InstallationBreakdown(ctx context.Context, now time.Time) ([]db.BreakdownRow, error)
	ListInstallations(ctx context.Context, platform, flavor string, limit, offset int) ([]db.InstallationRow, int64, error)
}

// Apps is the app version gate as the page reads it.
type Apps interface {
	Policy() appconfig.Policy
}

// Deps is what the page needs.
type Deps struct {
	Source Source
	Apps   Apps
}

// Page is the Devices page.
type Page struct {
	*sharedui.Screen
	source Source
	apps   Apps
}

// NewPage parses the templates of the page.
func NewPage(site *sharedui.Site, d Deps) (*Page, error) {
	screen, err := site.Screen("devices", files, sharedui.Options{Columns: Columns()})
	if err != nil {
		return nil, err
	}
	return &Page{Screen: screen, source: d.Source, apps: d.Apps}, nil
}

// Routes registers the routes of the page.
func (h *Page) Routes(handle sharedui.Handle) {
	handle("GET "+menu.PathDevices, h.getPage)
}

// installationRow is a row of the installations table.
type installationRow struct {
	db.InstallationRow
	BelowMin bool // the app version is below the configured minimum
}

type devicesData struct {
	Breakdown        []db.BreakdownRow
	Totals           activeTotals
	Shares           []share
	Rows             []installationRow
	Platform, Flavor string
	Platforms        []string
	Flavors          []string
	Pager            table.Pager
}

func (h *Page) getPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	d := devicesData{
		Platform:  table.OneOf(q.Get("platform"), "android", "ios"),
		Flavor:    table.OneOf(q.Get("flavor"), "dev", "qa", "stg", "prod"),
		Platforms: []string{"android", "ios"},
		Flavors:   []string{"dev", "qa", "stg", "prod"},
	}
	var errs []string
	var err error
	if d.Breakdown, err = h.source.InstallationBreakdown(ctx, h.Clock.Now()); err != nil {
		h.LoadErr(r, "device counts", err, &errs)
	}
	d.Totals, d.Shares = summarise(d.Breakdown)
	pg := table.PageParam(r)
	rows, total, err := h.source.ListInstallations(ctx, d.Platform, d.Flavor, table.PageSize, (pg-1)*table.PageSize)
	if err != nil {
		h.LoadErr(r, "devices", err, &errs)
	}
	policy := h.apps.Policy()
	for _, row := range rows {
		d.Rows = append(d.Rows, installationRow{InstallationRow: row, BelowMin: policy.Outdated(row.Platform, row.AppVersion)})
	}
	fq := url.Values{}
	if d.Platform != "" {
		fq.Set("platform", d.Platform)
	}
	if d.Flavor != "" {
		fq.Set("flavor", d.Flavor)
	}
	d.Pager = table.NewPager(menu.PathDevices, fq, pg, total)
	h.Render(w, r, http.StatusOK, h.WithErrors(h.View(r, "devices", d), errs))
}
