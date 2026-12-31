package widget

import (
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/monitor/jobstatus"
)

func TestPills(t *testing.T) {
	tests := []struct {
		name string
		got  Pill
		want Pill
	}{
		{"running wins over error", JobPill(jobstatus.Job{Running: true, LastError: "x"}), Pill{"running", "info"}},
		{"failed job", JobPill(jobstatus.Job{Runs: 1, LastError: "x"}), Pill{"error", "bad"}},
		{"idle job", JobPill(jobstatus.Job{Runs: 1}), Pill{"idle", "ok"}},
		{"new job", JobPill(jobstatus.Job{}), Pill{"not run yet", "neutral"}},
		{"pending push", PushPill(db.PushPending), Pill{"pending", "warn"}},
		{"unknown push", PushPill("other"), Pill{"other", "neutral"}},
		{"warn level", LevelPill("WARN"), Pill{"WARN", "warn"}},
		{"debug level", LevelPill("DEBUG"), Pill{"DEBUG", "neutral"}},
		{"yes", YesNoPill(true), Pill{"yes", "ok"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Fatalf("pill = %+v, want %+v", tt.got, tt.want)
			}
		})
	}
}
