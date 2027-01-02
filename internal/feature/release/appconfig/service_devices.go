package appconfig

import (
	"context"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Devices are the installations in use, by platform and app version.
type Devices []db.BreakdownRow

// Devices counts the installations in use.
func (s *Service) Devices(ctx context.Context) (Devices, error) {
	return s.store.InstallationBreakdown(ctx, s.clk.Now())
}

// Below counts the installations of platform seen in the last 30 days whose
// version is older than minVersion: those a new minimum would block.
func (d Devices) Below(platform, minVersion string) (n int64) {
	floor, ok := ParseVersion(minVersion)
	if !ok {
		return 0
	}
	for _, r := range d {
		if v, ok := ParseVersion(r.AppVersion); ok && r.Platform == platform && v.Compare(floor) < 0 {
			n += r.Active30d
		}
	}
	return n
}
