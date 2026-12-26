package appversions

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/ui"
)

// Columns explains every column of the tables of this page, by table id.
func Columns() map[string][]ui.Column {
	return map[string][]ui.Column{
		"appHistory": {
			{Name: "Time", Help: "When the change was applied (UTC)."},
			{Name: "Platform", Help: "android or ios."},
			{Name: "Who", Help: "Admin account that applied it."},
			{Name: "Minimum version", Help: "Old → new. Builds below it get 426 update_required."},
			{Name: "Latest version", Help: "Old → new. Announced for the optional “update available” banner."},
			{Name: "Update URL", Help: "Old → new. Store page the app sends users to."},
		},
	}
}
