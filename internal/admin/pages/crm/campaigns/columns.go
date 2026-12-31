package campaigns

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
)

// Columns explains every column of the tables of this page, by table id.
func Columns() map[string][]table.Column {
	return map[string][]table.Column{
		"campaigns": {
			{Name: "Campaign", Help: "Its name and category."},
			{Name: "When", Help: "What sends it, and to which segment."},
			{Name: "Status", Help: "draft, running, paused or ended."},
			{Name: "Waiting", Help: "Eligible, not decided yet (the wait is not over)."},
			{Name: "Sent", Help: "People a message was made for."},
			{Name: "Control", Help: "Held back to compare with (10% of a promotion)."},
			{Name: "Blocked", Help: "Not eligible when due: goal reached, preference off, expired, trigger repeated, left the segment, or push only and no device."},
			{Name: "In-app", Help: "Messages the app showed · whose button was pressed. Test messages are in no number."},
			{Name: "Push", Help: "Pushes FCM accepted · opened (needs usage tracking on) · never sent (no device, limit, quiet hours, goal reached, seen in the app...)."},
			{Name: "Actions", Help: "Report counts eligible, delivered and converted people; Preview fills the text; Test sends it to a test account; Start, Pause and End ask first."},
		},
	}
}
