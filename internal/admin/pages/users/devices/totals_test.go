package devices

import (
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

func TestSummarise(t *testing.T) {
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
}
