package accounts

import (
	"testing"
	"time"
)

func TestNewDailyChart_CoversThirtyUTCDaysEndingToday(t *testing.T) {
	now := time.Date(2026, 12, 22, 23, 59, 0, 0, time.UTC)
	today := now.Unix() / 86400
	c := newDailyChart(now, map[int64]int64{today: 4, today - 29: 2, today - 30: 100}, "things")
	if len(c.Bars) != 30 || c.Total != 6 || c.Peak != 4 || c.Bars[29].Pct != 100 || c.Bars[0].Pct != 50 || c.Bars[29].Label != "Dec 22" {
		t.Fatalf("%+v", c)
	}
}
