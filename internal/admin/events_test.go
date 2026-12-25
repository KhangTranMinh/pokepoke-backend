package admin

import (
	"database/sql"
	"net/http"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

func TestEvents_ShowsCountsAndTheNewestEventsFiltered(t *testing.T) {
	e := newEnv(t)
	e.addAsh(t)
	now := e.clk.Now().UnixMilli()
	err := e.db.InTx(t.Context(), func(tx *sql.Tx) error {
		for _, ev := range []db.Event{
			{ID: "1", Name: "screen_viewed", Source: "client", Properties: `{"screen":"home"}`, InstallationID: "abcdef01-rest", SessionID: "12345678-rest", Seq: 7},
			{ID: "2", Name: "logged_in", Source: "server", Properties: `{}`, UserID: flagUser},
		} {
			ev.OccurredAt, ev.ReceivedAt = now, now
			if _, err := db.InsertEventTx(t.Context(), tx, ev); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	c := e.login(t)
	body := e.get(t, c, "/admin/events")
	mustContain(t, body, `href="/admin/events" class="active"`, "a***@example.com", "{&#34;screen&#34;:&#34;home&#34;}", "abcdef01", "12345678", ">logged_in</a>")
	if strings.Contains(body, "ketchum") || strings.Contains(body, "-rest") {
		t.Error("the page shows a whole email or id")
	}
	for path, hidden := range map[string]string{"/admin/events?source=server": "abcdef01", "/admin/events?name=screen_viewed": "a***@"} {
		if strings.Contains(e.get(t, c, path), hidden) {
			t.Errorf("%s still shows %s", path, hidden)
		}
	}
	// A filter value that is not in the list is ignored.
	mustContain(t, e.get(t, c, "/admin/events?name=%3Cscript%3E&source=x"), "abcdef01", "a***@")
	if rec := e.do(http.MethodGet, "/admin/events", nil); rec.Code != http.StatusSeeOther {
		t.Errorf("without login: %d", rec.Code)
	}
}
