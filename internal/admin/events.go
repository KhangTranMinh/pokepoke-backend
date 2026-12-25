package admin

import (
	"net/http"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// The Events page is read only: how many events of each name arrived lately and
// the newest ones (docs/api.md §15). Users appear only as a masked email; the
// filters are fixed lists, so nothing personal ever goes into the URL.

const (
	eventsPath = "/admin/events"
	eventsRows = 100
)

type eventRow struct {
	db.EventRow
	At, Received        time.Time
	User                string // masked email, "" = not signed in
	Installation, Visit string // first 8 characters of the ids
}

type eventsData struct {
	Name, Source   string // the filters in effect, "" = all
	Names, Sources []string
	Counts         []db.EventCount
	Rows           []eventRow
	Limit          int
}

// shortID is enough of a UUID to tell rows apart.
func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func (h *Handler) events(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	sources := []string{events.SourceClient, events.SourceServer}
	d := eventsData{Names: events.Names(), Sources: sources, Limit: eventsRows}
	d.Name, d.Source = oneOf(q.Get("name"), d.Names...), oneOf(q.Get("source"), sources...)
	var errs []string
	now := h.cfg.Clock.Now()
	counts, err := h.cfg.Source.EventCounts(r.Context(), now.Add(-24*time.Hour).UnixMilli(), now.Add(-7*24*time.Hour).UnixMilli())
	if err != nil {
		h.loadErr(r, "event counts", err, &errs)
	}
	d.Counts = counts
	rows, err := h.cfg.Source.LatestEvents(r.Context(), d.Name, d.Source, eventsRows)
	if err != nil {
		h.loadErr(r, "events", err, &errs)
	}
	for _, e := range rows {
		row := eventRow{EventRow: e, At: msTime(e.OccurredAt), Received: msTime(e.ReceivedAt), Installation: shortID(e.InstallationID), Visit: shortID(e.SessionID)}
		if e.Email != "" {
			row.User = maskEmail(e.Email)
		}
		d.Rows = append(d.Rows, row)
	}
	h.render(w, r, http.StatusOK, "events", h.withErrors(h.page(r, "events", d), errs))
}
