package db

import (
	"database/sql"
	"strings"
	"testing"
)

func TestEvents_ListFiltersAndCounts(t *testing.T) {
	d := openMigrated(t)
	ctx := t.Context()
	if err := d.CreateUser(ctx, NewUser{ID: "u1", Email: "a@example.com", DisplayName: "A", CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	err := d.InTx(ctx, func(tx *sql.Tx) error {
		for _, e := range []Event{
			{ID: "1", Name: "app_opened", Source: "client", OccurredAt: 10},
			{ID: "2", Name: "app_opened", Source: "client", OccurredAt: 200, UserID: "u1", InstallationID: "i", SessionID: "s", Seq: 1},
			{ID: "3", Name: "logged_in", Source: "server", OccurredAt: 300},
		} {
			e.Properties = "{}"
			if _, err := InsertEventTx(ctx, tx, e); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, source, want string }{
		{"", "", "3,2,1"}, {"app_opened", "", "2,1"}, {"", "server", "3"}, {"app_opened", "server", ""}, {"logged_in", "server", "3"},
	} {
		rows, err := d.LatestEvents(ctx, c.name, c.source, 10)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
		if got := strings.Join(ids, ","); got != c.want {
			t.Errorf("%q %q: %q, want %q", c.name, c.source, got, c.want)
		}
	}
	rows, err := d.LatestEvents(ctx, "", "", 2)
	if err != nil || len(rows) != 2 || rows[1].Email != "a@example.com" || rows[1].Seq != 1 || rows[0].Email != "" {
		t.Fatalf("rows %+v, %v", rows, err)
	}
	counts, err := d.EventCounts(ctx, 100, 5)
	if err != nil || len(counts) != 2 || counts[0] != (EventCount{Name: "app_opened", Source: "client", Day: 1, Week: 2}) {
		t.Errorf("counts %+v, %v", counts, err)
	}
}

// Attribution and /admin/crm/events must not walk the whole table (or, worse, every
// anonymous event through events_user).
func TestEvents_QueriesUseTheirIndexes(t *testing.T) {
	d := openMigrated(t)
	for query, index := range map[string]string{
		"UPDATE events SET user_id = 'u' WHERE session_id = 's' AND installation_id = 'i' AND +user_id IS NULL":                "events_session",
		"SELECT DISTINCT user_id FROM events WHERE session_id = 's' AND installation_id = 'i' AND user_id IS NOT NULL LIMIT 2": "events_session",
		"SELECT * FROM events ORDER BY occurred_at DESC LIMIT 100":                                                             "events_time",
		"SELECT * FROM events WHERE name = 'a' AND source IN ('client','server') ORDER BY occurred_at DESC LIMIT 100":          "events_name",
		"SELECT * FROM events WHERE source = 'server' ORDER BY occurred_at DESC LIMIT 100":                                     "events_source",
		"DELETE FROM events WHERE occurred_at < 1":                                                                             "events_time",
		"SELECT * FROM events WHERE user_id = 'u' ORDER BY occurred_at":                                                        "events_user",
	} {
		rows, err := d.Read.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+query)
		if err != nil {
			t.Fatal(err)
		}
		plan := ""
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan += detail + "; "
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		_ = rows.Close()
		if !strings.Contains(plan, index) {
			t.Errorf("%s: plan %q, want %s", query, plan, index)
		}
	}
}
