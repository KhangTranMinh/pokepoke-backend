package appversions

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
)

// Columns explains every column of the tables of this page, by table id.
func Columns() map[string][]table.Column {
	return map[string][]table.Column{
		"appHistory": {
			{Name: "Time", Help: "When the change was applied (UTC)."},
			{Name: "Platform", Help: "android or ios."},
			{Name: "Who", Help: "Admin account that applied it."},
			{Name: "Change", Help: "Only what changed, old → new (open “All settings after” for the full state). Builds below the minimum version get 426 update_required; the latest version is announced for the optional update banner."},
		},
	}
}
