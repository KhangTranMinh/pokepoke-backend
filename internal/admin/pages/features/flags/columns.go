package flags

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/ui"
)

// Columns explains every column of the tables of this page, by table id.
func Columns() map[string][]ui.Column {
	return map[string][]ui.Column{
		"features": {
			{Name: "Feature", Help: "Key the apps receive from /v1/features, and what switching it off does. Click it to change it."},
			{Name: "Switched", Help: "Master switch. off = nobody gets the feature."},
			{Name: "Android", Help: "Minimum Android app version that gets it (0.0.0 = any); “no” = not on Android."},
			{Name: "iOS", Help: "Minimum iOS app version that gets it (0.0.0 = any); “no” = not on iOS."},
			{Name: "Rollout", Help: "Share of users (installations when signed out) who get it, besides the listed users."},
			{Name: "Listed users", Help: "Accounts switched on individually."},
			{Name: "Actions", Help: "Edit the settings and the listed users."},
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
			{Name: "Change", Help: "Old → new settings, or the user added to / removed from the list (email masked)."},
		},
	}
}
