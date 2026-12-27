package db

import (
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/pressly/goose/v3"
)

// Campaigns saved with the old deeplinks must open the new ones after 022.
func TestDeeplinkMigration_RewritesSavedCampaigns(t *testing.T) {
	d, err := Open(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	migrateBefore(t, d, "022")

	want := map[string]string{
		"store": "me/credit", "store/subscription": "me/subscription", "me/credit": "me/credit", "rewards": "rewards", "": "",
	}
	for link := range want {
		if _, err := d.Write.ExecContext(t.Context(), `INSERT INTO campaigns
			(name, kind, category, template, content, link, expiry_seconds, created_at, created_by, updated_at, updated_by)
			VALUES (?, 'once', 'service', 'popup', '{}', ?, 60, 1, 'a', 1, 'a')`, "was:"+link, link); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	for old, link := range want {
		var got string
		if err := d.Write.QueryRowContext(t.Context(), "SELECT link FROM campaigns WHERE name = ?", "was:"+old).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != link {
			t.Errorf("%q became %q, want %q", old, got, link)
		}
	}
}

// migrateBefore runs the migrations with a number lower than number.
func migrateBefore(t *testing.T, d *DB, number string) {
	t.Helper()
	before := fstest.MapFS{}
	names, err := fs.Glob(migrationsFS, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if filepath.Base(n) >= number {
			continue
		}
		b, err := migrationsFS.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		before[filepath.Base(n)] = &fstest.MapFile{Data: b}
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, d.Write, before)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
}
