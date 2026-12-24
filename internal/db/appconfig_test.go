package db

import (
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/pressly/goose/v3"
)

func TestAppConfigMigration_TablesConstrainThePlatform(t *testing.T) {
	d, err := Open(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, err := d.AppConfig(t.Context()); err != nil || len(got) != 0 {
		t.Fatalf("fresh config = %v err=%v", got, err)
	}
	if _, _, err := d.SaveAppConfig(t.Context(), AppConfigChange{Platform: "web", New: AppValues{MinVersion: "1.0.0"}}); err == nil {
		t.Error("platform web was stored")
	}
	if h, err := d.AppConfigHistory(t.Context(), 10); err != nil || len(h) != 0 {
		t.Errorf("history = %v err=%v", h, err)
	}

	// A binary rollback: the older migration set must still start on this database.
	older := fstest.MapFS{}
	names, err := fs.Glob(migrationsFS, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if filepath.Base(n) >= "007" {
			continue
		}
		b, err := migrationsFS.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		older[filepath.Base(n)] = &fstest.MapFile{Data: b}
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, d.Write, older)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Up(t.Context()); err != nil {
		t.Fatalf("older migrations on the new schema: %v", err)
	}
}

func TestSaveAppConfig_WritesRowAndHistoryTogether(t *testing.T) {
	d, err := Open(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	full := AppValues{MinVersion: "1.0.0", LatestVersion: "1.1.0", UpdateURL: "https://example.com"}
	c := AppConfigChange{Platform: "ios", New: full, ChangedAt: 10, ChangedBy: "admin", RequestID: "r1"}
	saved, changed, err := d.SaveAppConfig(t.Context(), c)
	if err != nil || !changed || saved.Old != noAppValues {
		t.Fatalf("saved=%+v changed=%v err=%v", saved, changed, err)
	}
	if _, changed, err = d.SaveAppConfig(t.Context(), c); err != nil || changed {
		t.Fatalf("same values: changed=%v err=%v", changed, err)
	}
	c.New, c.RequestID = AppValues{MinVersion: "1.1.0"}, "r2"
	if saved, _, err = d.SaveAppConfig(t.Context(), c); err != nil || saved.Old != full {
		t.Fatalf("saved=%+v err=%v", saved, err)
	}
	if got, err := d.AppConfig(t.Context()); err != nil || got["ios"] != c.New {
		t.Errorf("config=%v err=%v", got, err)
	}
	if h, err := d.AppConfigHistory(t.Context(), 10); err != nil || len(h) != 2 || h[0] != saved || h[1].New != full {
		t.Errorf("history=%+v err=%v", h, err)
	}

	// A failing history insert must leave the row as it was.
	if _, err := d.Write.ExecContext(t.Context(), "DROP TABLE app_config_history"); err != nil {
		t.Fatal(err)
	}
	c.New = AppValues{MinVersion: "2.0.0"}
	if _, changed, err := d.SaveAppConfig(t.Context(), c); err == nil || changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if got, err := d.AppConfig(t.Context()); err != nil || got["ios"].MinVersion != "1.1.0" {
		t.Errorf("config=%v err=%v", got, err)
	}
}
