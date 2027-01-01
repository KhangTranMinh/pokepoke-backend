package appversions

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// version is a minimum version in words: 0.0.0 blocks nobody.
func version(v string) string {
	if v == appconfig.NoMinimum {
		return "any version"
	}
	return v
}

// changedSettings is one line per setting a history entry changed.
func changedSettings(c db.AppConfigChange) []widget.Change {
	var out []widget.Change
	for _, f := range []widget.Change{
		{Name: "Minimum version", Old: version(c.Old.MinVersion), New: version(c.New.MinVersion)},
		{Name: "Latest version", Old: c.Old.LatestVersion, New: c.New.LatestVersion},
		{Name: "Update URL", Old: c.Old.UpdateURL, New: c.New.UpdateURL},
	} {
		if f.Old != f.New {
			out = append(out, f)
		}
	}
	return out
}
