package journeys

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
)

// Columns explains every column of the tables of this page, by table id.
func Columns() map[string][]table.Column {
	return map[string][]table.Column{
		"journeyLinks": {
			{Name: "Step", Help: "Which move of the diagram: how far after (or before) the chosen step the later (or earlier) box is."},
			{Name: "From", Help: "What happened first. “Visit started” = nothing before it."},
			{Name: "To", Help: "What happened next. “Left the app” = the visit has nothing further."},
			{Name: "Visits", Help: "Visits that did this move."},
			{Name: "Share", Help: "Of all visits that contain the chosen step."},
		},
		"journeyFunnel": {
			{Name: "Step", Help: "Steps in the order they have to happen."},
			{Name: "People", Help: "Accounts that got this far; a signed-out installation counts as one person."},
			{Name: "Of step 1", Help: "Share of those who did step 1."},
			{Name: "Of previous", Help: "Share of those who did the step before."},
			{Name: "Left", Help: "Did the step before but not this one within the time limit. “make segment” starts a segment of accounts like them."},
			{Name: "Median time", Help: "Half of those who got here took less than this from the step before."},
		},
		"journeyDevices": {
			{Name: "Platform", Help: "android or ios."},
			{Name: "Device", Help: "Device model reported by the app."},
			{Name: "OS", Help: "Operating system version."},
			{Name: "App", Help: "App version name."},
			{Name: "Locale", Help: "Language the app is showing."},
			{Name: "Push", Help: "Whether notifications are on. iOS has no push: “Not available”."},
			{Name: "Last seen", Help: "Latest heartbeat signed in as this account."},
			{Name: "Installation", Help: "First characters of the installation id."},
		},
		"journeyTimeline": {
			{Name: "Time", Help: "When it happened, Vietnam time."},
			{Name: "What", Help: "Screen or event; ×n = the same screen n times in a row."},
			{Name: "On screen", Help: "Until the next screen of the visit."},
			{Name: "Source", Help: "client = sent by the app, server = recorded by the server."},
			{Name: "Properties", Help: "What the event carries."},
		},
	}
}
