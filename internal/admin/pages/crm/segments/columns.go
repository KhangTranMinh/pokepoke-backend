package segments

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
)

// Columns explains every column of the tables of this page, by table id.
func Columns() map[string][]table.Column {
	return map[string][]table.Column{
		"segments": {
			{Name: "Name", Help: "Opens the editor: conditions, count and history."},
			{Name: "Conditions", Help: "In words. AND = all of them, OR = any of them; brackets are groups."},
			{Name: "Changed", Help: "When and by whom it was last saved."},
			{Name: "Actions", Help: "Members shows who matches now; Duplicate starts a new segment with the same conditions; Delete asks before it removes."},
		},
		"segmentSample": {
			{Name: "Account", Help: "The first matching accounts, in a fixed order, not a random pick. Opens their journey."},
			{Name: "Email", Help: "Masked."},
			{Name: "Push", Help: "Whether this account can receive a push today."},
		},
		"segmentHistory": {
			{Name: "Time", Help: "UTC."},
			{Name: "By", Help: "Admin account."},
			{Name: "What", Help: "Created, changed or deleted."},
			{Name: "Change", Help: "The conditions, old → new, when they changed; the conditions of a new or deleted segment."},
		},
	}
}
