// Package accounts is the Users page: counts only, no email and no name.
package accounts

import (
	"context"
	"embed"
	"fmt"
	"net/http"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

//go:embed *.html
var files embed.FS

// Source is the counts of accounts and installations.
type Source interface {
	AdminUserStats(ctx context.Context, now time.Time) (db.UserStats, error)
	TopFavourites(ctx context.Context, limit int) ([]db.FavouritePokemon, error)
	NewUsersPerDay(ctx context.Context, sinceMillis int64) (map[int64]int64, error)
	NewInstallationsPerDay(ctx context.Context, sinceMillis int64) (map[int64]int64, error)
}

// Deps is what the page needs.
type Deps struct {
	Source Source
}

// Page is the Users page.
type Page struct {
	*sharedui.Screen
	source Source
}

// NewPage parses the templates of the page.
func NewPage(site *sharedui.Site, d Deps) (*Page, error) {
	screen, err := site.Screen("users", files, sharedui.Options{Columns: Columns()})
	if err != nil {
		return nil, err
	}
	return &Page{Screen: screen, source: d.Source}, nil
}

// Routes registers the routes of the page.
func (h *Page) Routes(handle sharedui.Handle) {
	handle("GET "+menu.PathUsers, h.getPage)
}

const (
	chartDays     = 30
	topFavourites = 10
)

type favouriteRow struct {
	db.FavouritePokemon
	Pct int // width of its bar, percent of the most favourited
}

type dailyChart struct {
	Total, Peak int64
	Bars        []widget.ChartBar
}

type usersData struct {
	db.UserStats
	Average                 string // favourites per user who has any
	Top                     []favouriteRow
	NewUsers, Installations dailyChart
}

// newDailyChart lays out the chartDays UTC days ending today.
func newDailyChart(now time.Time, perDay map[int64]int64, noun string) dailyChart {
	const daySeconds = 24 * 60 * 60
	today := now.Unix() / daySeconds
	var c dailyChart
	for d := today - chartDays + 1; d <= today; d++ {
		c.Total += perDay[d]
		c.Peak = max(c.Peak, perDay[d])
	}
	for d := today - chartDays + 1; d <= today; d++ {
		date := time.Unix(d*daySeconds, 0).UTC()
		b := widget.ChartBar{Title: fmt.Sprintf("%s: %d %s", date.Format("Mon Jan 2"), perDay[d], noun), Pct: widget.PercentOf(perDay[d], c.Peak)}
		if (today-d)%7 == 0 {
			b.Label = date.Format("Jan 2")
		}
		c.Bars = append(c.Bars, b)
	}
	return c
}

func (h *Page) getPage(w http.ResponseWriter, r *http.Request) {
	ctx, now := r.Context(), h.Clock.Now()
	src := h.source
	var (
		d    usersData
		errs []string
		err  error
	)
	if d.UserStats, err = src.AdminUserStats(ctx, now); err != nil {
		h.LoadErr(r, "users", err, &errs)
	}
	d.Average = "-"
	if d.UsersWithFavourites > 0 {
		d.Average = fmt.Sprintf("%.1f", float64(d.Favourites)/float64(d.UsersWithFavourites))
	}
	top, err := src.TopFavourites(ctx, topFavourites)
	if err != nil {
		h.LoadErr(r, "top favourites", err, &errs)
	}
	for _, p := range top {
		d.Top = append(d.Top, favouriteRow{FavouritePokemon: p, Pct: widget.PercentOf(p.Count, top[0].Count)})
	}
	// From the first midnight of the chart.
	since := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -(chartDays - 1)).UnixMilli()
	users, err := src.NewUsersPerDay(ctx, since)
	if err != nil {
		h.LoadErr(r, "new users per day", err, &errs)
	}
	installs, err := src.NewInstallationsPerDay(ctx, since)
	if err != nil {
		h.LoadErr(r, "new installations per day", err, &errs)
	}
	d.NewUsers = newDailyChart(now, users, "new users")
	d.Installations = newDailyChart(now, installs, "new installations")
	h.Render(w, r, http.StatusOK, h.WithErrors(h.View(r, "users", d), errs))
}
