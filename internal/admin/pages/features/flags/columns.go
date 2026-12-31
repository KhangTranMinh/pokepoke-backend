package flags

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
)

// Columns explains every column of the tables of this page, by table id.
func Columns() map[string][]table.Column {
	return map[string][]table.Column{
		"features": {
			{Name: "Feature", Help: "Key the apps receive from /v1/features, and what switching it off does. Click it to change it."},
			{Name: "Switched", Help: "Master switch. off = nobody gets the feature."},
			{Name: "Android", Help: "Android app versions that get it: any version, or from a minimum; off = not on Android."},
			{Name: "iOS", Help: "iOS app versions that get it: any version, or from a minimum; off = not on iOS."},
			{Name: "Rollout", Help: "Share of users (installations when signed out) who get it, besides the listed users."},
			{Name: "Listed users", Help: "Accounts switched on individually."},
		},
		"featureUsers": {
			{Name: "Name", Help: "Display name of the account."},
			{Name: "Email", Help: "Email of the account, masked."},
			{Name: "Added", Help: "When the user was listed (UTC)."},
			{Name: "Who", Help: "Admin account that added them."},
			{Name: "Remove", Help: "Takes the user off the list, after a confirmation."},
		},
		"featureHistory": {
			{Name: "Time", Help: "When the change was applied (UTC)."},
			{Name: "Feature", Help: "Flag key."},
			{Name: "Who", Help: "Admin account that applied it."},
			{Name: "Change", Help: "Only what changed, old → new (open “All settings after” for the full state), or the user added to / removed from the list (email masked)."},
		},
	}
}
