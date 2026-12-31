package devices

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
)

// Columns explains every column of the tables of this page, by table id.
func Columns() map[string][]table.Column {
	return map[string][]table.Column{
		"breakdown": {
			{Name: "Platform", Help: "android or ios, as reported by the app."},
			{Name: "Flavor", Help: "App build variant: dev, qa, stg or prod."},
			{Name: "Version", Help: "App version name."},
			{Name: "24 hours", Help: "Installations of this group that sent a heartbeat in the last 24 hours."},
			{Name: "7 days", Help: "Same, over the last 7 days (includes the 24-hour ones)."},
			{Name: "30 days", Help: "Same, over the last 30 days (includes the 7-day ones)."},
		},
		"installations": {
			{Name: "Platform", Help: "android or ios."},
			{Name: "Flavor", Help: "App build variant: dev, qa, stg or prod."},
			{Name: "Device", Help: "Device model reported by the app. “smoke” is the fake device sent by the deploy smoke test."},
			{Name: "OS", Help: "Operating system version."},
			{Name: "App", Help: "App version name, with the build number in brackets. “below min” = older than the minimum version of its platform, so the app is told to update."},
			{Name: "Locale", Help: "Language the app is showing."},
			{Name: "Push on", Help: "Whether the device allows the app to show notifications."},
			{Name: "Signed in", Help: "Whether the latest heartbeat carried a valid sign-in. An expired access token shows as no until the app refreshes it. Names and emails are never shown."},
			{Name: "First seen", Help: "First heartbeat received from this installation."},
			{Name: "Last seen", Help: "Latest heartbeat. Rows silent for 90 days are deleted."},
		},
	}
}
