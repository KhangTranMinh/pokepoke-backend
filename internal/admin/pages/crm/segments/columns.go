package segments

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/ui"
)

// Columns explains every column of the tables of this page, by table id.
func Columns() map[string][]ui.Column {
	return map[string][]ui.Column{
		"segments": {
			{Name: "Name", Help: "Opens the editor: conditions, count and history."},
			{Name: "Conditions", Help: "In words. AND = all of them, OR = any of them; brackets are groups."},
			{Name: "Changed", Help: "When and by whom it was last saved."},
			{Name: "Actions", Help: "Edit opens the editor; Members shows who matches now; Duplicate starts a new segment with the same conditions; Delete asks before it removes."},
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
			{Name: "Before", Help: "Conditions before the change."},
			{Name: "After", Help: "Conditions after the change."},
		},
	}
}
