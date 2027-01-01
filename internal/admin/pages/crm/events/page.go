// Package events is read only: how many events of each name arrived lately and
// the newest ones (docs/api.md §15). Users appear only as a masked email; the
// filters are fixed lists, so nothing personal ever goes into the URL.
package events

import (
	"context"
	"embed"
	"net/http"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
	eventlog "github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

//go:embed *.html
var files embed.FS

// Events is the stored events (implemented by *events.Service).
type Events interface {
	Counts(ctx context.Context) ([]db.EventCount, error)
	Latest(ctx context.Context, name, source string, limit int) ([]db.EventRow, error)
}

// Deps is what the page needs.
type Deps struct {
	Events Events
}

// Page is the Events page.
type Page struct {
	*sharedui.Screen
	events Events
}

// NewPage parses the templates of the page.
func NewPage(site *sharedui.Site, d Deps) (*Page, error) {
	screen, err := site.Screen("events", files, sharedui.Options{Columns: Columns()})
	if err != nil {
		return nil, err
	}
	return &Page{Screen: screen, events: d.Events}, nil
}

// Routes registers the routes of the page.
func (h *Page) Routes(handle sharedui.Handle) {
	handle("GET "+menu.PathEvents, h.getPage)
}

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

func (h *Page) getPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	sources := []string{eventlog.SourceClient, eventlog.SourceServer}
	d := eventsData{Names: eventlog.Names(), Sources: sources, Limit: eventsRows}
	d.Name, d.Source = table.OneOf(q.Get("name"), d.Names...), table.OneOf(q.Get("source"), sources...)
	var errs []string
	counts, err := h.events.Counts(r.Context())
	if err != nil {
		h.LoadErr(r, "event counts", err, &errs)
	}
	d.Counts = counts
	rows, err := h.events.Latest(r.Context(), d.Name, d.Source, eventsRows)
	if err != nil {
		h.LoadErr(r, "events", err, &errs)
	}
	for _, e := range rows {
		row := eventRow{EventRow: e, At: format.MsTime(e.OccurredAt), Received: format.MsTime(e.ReceivedAt), Installation: format.ShortID(e.InstallationID), Visit: format.ShortID(e.SessionID)}
		if e.Email != "" {
			row.User = format.MaskEmail(e.Email)
		}
		d.Rows = append(d.Rows, row)
	}
	h.Render(w, r, http.StatusOK, h.WithErrors(h.View(r, "events", d), errs))
}

const eventsRows = 100
