package format

import (
	"testing"
	"time"
)

func TestAgo(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		t    time.Time
		want string
	}{
		{"zero time", time.Time{}, "-"},
		{"now", now, "just now"},
		{"seconds ago", now.Add(-42 * time.Second), "42 s ago"},
		{"minutes ago", now.Add(-3*time.Minute - 10*time.Second), "3 min ago"},
		{"hours ago", now.Add(-47 * time.Hour), "47 h ago"},
		{"days ago", now.Add(-10 * 24 * time.Hour), "10 days ago"},
		{"future", now.Add(12 * time.Minute), "in 12 min"},
		{"far future", now.Add(72 * time.Hour), "in 3 days"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ago(now, tt.t); got != tt.want {
				t.Fatalf("ago = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestHumanDuration(t *testing.T) {
	tests := []struct {
		d    time.Duration
		want string
	}{
		{0, "0s"},
		{640 * time.Millisecond, "640ms"},
		{2300 * time.Millisecond, "2.3s"},
		{59960 * time.Millisecond, "1 min"},
		{5 * time.Minute, "5 min"},
		{95 * time.Second, "1 min 35 s"},
		{90*time.Minute + 2*time.Second, "1 h 30 min"},
		{12 * time.Hour, "12 h"},
		{24 * time.Hour, "1 day"},
		{51*time.Hour + 20*time.Minute, "2 days 3 h"},
		{48*time.Hour + 5*time.Minute, "2 days 5 min"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			if got := HumanDuration(tt.d); got != tt.want {
				t.Fatalf("humanDuration(%v) = %q, want %q", tt.d, got, tt.want)
			}
		})
	}
}

func TestMoments(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	if m := NewMoment(now, MsTime(0)); !m.Zero || Abs(time.Time{}) != "-" {
		t.Errorf("zero moment = %+v", m)
	}
	m := NewMoment(now, MsTime(now.Add(-time.Hour).UnixMilli()))
	if m.Rel != "1 h ago" || m.Abs != "2026-12-15 09:00:00 UTC" || m.ISO != "2026-12-15T09:00:00Z" {
		t.Errorf("moment = %+v", m)
	}
	if got := NextMoment(now, now.Add(-time.Minute)).Rel; got != "due now" {
		t.Errorf("past next run = %q", got)
	}
	if got := NextMoment(now, now.Add(time.Hour)).Rel; got != "in 1 h" {
		t.Errorf("future next run = %q", got)
	}
	if !NextMoment(now, time.Time{}).Zero {
		t.Error("unknown next run is not zero")
	}
}
