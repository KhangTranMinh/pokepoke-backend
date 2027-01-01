package appconfig

import (
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

func TestDevices_BelowCountsTheOlderVersionsOfOnePlatform(t *testing.T) {
	devices := Devices{
		{Platform: Android, AppVersion: "1.2.0", Active30d: 2},
		{Platform: Android, AppVersion: "1.3.0", Active30d: 4},
		{Platform: Android, AppVersion: "unreadable", Active30d: 8},
		{Platform: IOS, AppVersion: "1.0.0", Active30d: 16},
	}
	for _, tt := range []struct {
		platform, minVersion string
		want                 int64
	}{
		{Android, "1.3.0", 2},
		{Android, "1.3.1", 6},
		{IOS, "1.3.0", 16},
		{Android, NoMinimum, 0},
		{Android, "x", 0},
	} {
		if got := devices.Below(tt.platform, tt.minVersion); got != tt.want {
			t.Errorf("Below(%s, %s) = %d, want %d", tt.platform, tt.minVersion, got, tt.want)
		}
	}
	if (Devices{db.BreakdownRow{}}).Below("", "1.0.0") != 0 {
		t.Error("a row without a version is counted")
	}
}
