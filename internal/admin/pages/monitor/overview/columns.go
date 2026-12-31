package overview

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
)

// Columns explains every column of the tables of this page, by table id.
func Columns() map[string][]table.Column {
	return map[string][]table.Column{
		"jobs": {
			{Name: "Job", Help: "Name of a background task inside this server process, with what it does."},
			{Name: "State", Help: "running = in progress now; idle = the last finished run succeeded; error = the last finished run failed; not run yet = no run has finished since the server started."},
			{Name: "Last started", Help: "When the latest run began."},
			{Name: "Duration", Help: "How long the latest finished run took."},
			{Name: "Runs", Help: "Runs finished since the server started (resets on restart)."},
			{Name: "Next run", Help: "When the next run is expected; “due now” means it is about to start or has just been rescheduled."},
			{Name: "Last error", Help: "Message of the last finished run if it failed, and when. Cleared by the next successful run."},
		},
	}
}
