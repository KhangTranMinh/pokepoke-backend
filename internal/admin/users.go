package admin

// Trang /admin/users: chỉ có số đếm, không hiện email hay tên người dùng.

import (
	"fmt"
	"net/http"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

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
	Bars        []chartBar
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
		b := chartBar{Title: fmt.Sprintf("%s: %d %s", date.Format("Mon Jan 2"), perDay[d], noun), Pct: percentOf(perDay[d], c.Peak)}
		if (today-d)%7 == 0 {
			b.Label = date.Format("Jan 2")
		}
		c.Bars = append(c.Bars, b)
	}
	return c
}

func (h *Handler) users(w http.ResponseWriter, r *http.Request) {
	ctx, now := r.Context(), h.cfg.Clock.Now()
	src := h.cfg.Source
	var (
		d    usersData
		errs []string
		err  error
	)
	if d.UserStats, err = src.AdminUserStats(ctx, now); err != nil {
		h.loadErr(r, "users", err, &errs)
	}
	d.Average = "-"
	if d.UsersWithFavourites > 0 {
		d.Average = fmt.Sprintf("%.1f", float64(d.Favourites)/float64(d.UsersWithFavourites))
	}
	top, err := src.TopFavourites(ctx, topFavourites)
	if err != nil {
		h.loadErr(r, "top favourites", err, &errs)
	}
	for _, p := range top {
		d.Top = append(d.Top, favouriteRow{FavouritePokemon: p, Pct: percentOf(p.Count, top[0].Count)})
	}
	// From the first midnight of the chart.
	since := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -(chartDays - 1)).UnixMilli()
	users, err := src.NewUsersPerDay(ctx, since)
	if err != nil {
		h.loadErr(r, "new users per day", err, &errs)
	}
	installs, err := src.NewInstallationsPerDay(ctx, since)
	if err != nil {
		h.loadErr(r, "new installations per day", err, &errs)
	}
	d.NewUsers = newDailyChart(now, users, "new users")
	d.Installations = newDailyChart(now, installs, "new installations")
	h.render(w, r, http.StatusOK, "users", h.withErrors(h.page(r, "users", d), errs))
}
