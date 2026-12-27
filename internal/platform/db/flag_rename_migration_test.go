package db

import (
	"path/filepath"
	"testing"
)

// The settings saved for the flag inapp must belong to inapp_message after 023.
func TestFlagRenameMigration_KeepsTheSettings(t *testing.T) {
	d, err := Open(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	migrateBefore(t, d, "023")
	for _, q := range []string{
		`INSERT INTO feature_flags VALUES ('inapp', 1, 1, 1, '0.0.0', '0.0.0', 100, 1, 'a')`,
		`INSERT INTO feature_flag_history (key, action, old_value, new_value, changed_at, changed_by, request_id)
			VALUES ('inapp', 'update', 'off', 'on', 1, 'a', 'r')`,
	} {
		if _, err := d.Write.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	flags, err := d.FeatureFlags(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, old := flags["inapp"]; old || !flags["inapp_message"].Enabled || flags["inapp_message"].Percent != 100 {
		t.Errorf("flags = %+v", flags)
	}
	if h, err := d.FeatureFlagHistory(t.Context(), "inapp_message", 10); err != nil || len(h) != 1 {
		t.Errorf("history = %+v err=%v", h, err)
	}
}
