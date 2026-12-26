package devices

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// share is one bar of the platform split (30-day active installations).
type share struct {
	Platform string
	N        int64
	Pct      int
}

type activeTotals struct{ Day, Week, Month int64 }

// summarise derives the device totals and the platform split from the breakdown
// (rows come ordered by platform).
func summarise(rows []db.BreakdownRow) (t activeTotals, shares []share) {
	for _, r := range rows {
		t.Day += r.Active1d
		t.Week += r.Active7d
		t.Month += r.Active30d
		if n := len(shares); n == 0 || shares[n-1].Platform != r.Platform {
			shares = append(shares, share{Platform: r.Platform})
		}
		shares[len(shares)-1].N += r.Active30d
	}
	for i := range shares {
		if t.Month > 0 {
			shares[i].Pct = int((shares[i].N*100 + t.Month/2) / t.Month)
		}
	}
	return t, shares
}
