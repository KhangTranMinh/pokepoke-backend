package logs

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
)

// Columns explains every column of the tables of this page, by table id.
func Columns() map[string][]table.Column {
	return map[string][]table.Column{
		"logs": {
			{Name: "Time", Help: "When the line was written."},
			{Name: "Level", Help: "INFO = normal activity; WARN = something unusual that was handled; ERROR = something failed and may need attention."},
			{Name: "Message", Help: "Short event name. Open the JSON to see all its fields."},
			{Name: "Request id", Help: "Id of the HTTP request that wrote the line (also sent in the X-Request-Id header); empty for background jobs. Click it to see that request only."},
			{Name: "JSON", Help: "Opens the complete structured line above the table."},
		},
	}
}
