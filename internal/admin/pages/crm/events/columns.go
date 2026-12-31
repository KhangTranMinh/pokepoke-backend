package events

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
)

// Columns explains every column of the tables of this page, by table id.
func Columns() map[string][]table.Column {
	return map[string][]table.Column{
		"eventCounts": {
			{Name: "Name", Help: "Event name (docs/api.md §15). Click it to see its newest events."},
			{Name: "Source", Help: "client = sent by an app; server = recorded by the server together with the action."},
			{Name: "24 hours", Help: "Events that happened in the last 24 hours."},
			{Name: "7 days", Help: "Same, over the last 7 days (includes the 24-hour ones)."},
		},
		"events": {
			{Name: "Happened", Help: "When it happened (UTC): the app's clock for client events."},
			{Name: "Received", Help: "When the server stored it (UTC). Much later than Happened = the app was offline."},
			{Name: "Name", Help: "Event name."},
			{Name: "Source", Help: "client = sent by an app; server = recorded by the server."},
			{Name: "Properties", Help: "Details of the event. Never emails, tokens or anything a user typed."},
			{Name: "User", Help: "Masked email of the account; empty = not signed in (yet)."},
			{Name: "Installation", Help: "Start of the random id of one app install."},
			{Name: "Session", Help: "Start of the id of one use of the app (not a sign-in session); empty = unknown or tracking turned off."},
			{Name: "Seq", Help: "Order of a client event within its session."},
		},
	}
}
