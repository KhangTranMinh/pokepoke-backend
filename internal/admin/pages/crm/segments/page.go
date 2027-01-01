// Package segments keeps the user groups of docs/design.md §13.8: a condition
// tree is edited with plain forms, counted without saving, and written in two
// steps (CSRF + one-use nonce). Only masked emails are shown.
package segments

import (
	"context"
	"embed"
	"net/http"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/segment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

//go:embed *.html
var files embed.FS

const (
	segmentSampleRows  = 20
	segmentHistoryRows = 20
)

// Segments keeps and evaluates the user groups (implemented by *segment.Service).
type Segments interface {
	List(ctx context.Context) ([]segment.Segment, error)
	Get(ctx context.Context, id int64) (segment.Segment, error)
	History(ctx context.Context, id int64, limit int) ([]db.SegmentChange, error)
	Save(ctx context.Context, c segment.Change) (int64, error)
	UsedBy(ctx context.Context, id int64) ([]string, error)
	Delete(ctx context.Context, id, revision int64, actor, requestID string) error
	Count(ctx context.Context, d segment.Definition) (segment.Counts, error)
	Sample(ctx context.Context, d segment.Definition, limit int) ([]db.SegmentMember, error)
}

// Deps is what the page needs.
type Deps struct {
	Segments Segments
}

// Page is the Segments page.
type Page struct {
	*sharedui.Screen
	svc  Segments
	runs form.OnceRuns // one run per confirmed save or delete
}

// NewPage parses the templates of the page.
func NewPage(site *sharedui.Site, d Deps) (*Page, error) {
	screen, err := site.Screen("segments", files, sharedui.Options{Columns: Columns()})
	if err != nil {
		return nil, err
	}
	return &Page{Screen: screen, svc: d.Segments}, nil
}

// Routes registers the routes of the page.
func (h *Page) Routes(handle sharedui.Handle) {
	handle("GET "+menu.PathSegments, h.getPage)
	handle("GET "+menu.PathSegments+"/new", h.getNewPage)
	handle("GET "+menu.PathSegments+"/edit", h.getEditPage)
	handle("POST "+menu.PathSegments, h.postForm)
	handle("POST "+menu.PathSegments+"/apply", h.postApply)
	handle("POST "+menu.PathSegments+"/delete", h.postDeleteReview)
	handle("POST "+menu.PathSegments+"/delete/apply", h.postDeleteApply)
}

func (h *Page) segmentsFailed(w http.ResponseWriter, r *http.Request, err error) {
	h.Log.ErrorContext(r.Context(), "admin: segments failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	http.Error(w, "something failed (see the log page)", http.StatusInternalServerError)
}

func (h *Page) renderSegments(w http.ResponseWriter, r *http.Request, status int, d segmentsData, errs []string) {
	d.CSRF, d.PushMeaning, d.MaxEventDays = h.SessionCSRF(r), segment.PushMeaning, segment.MaxEventDays
	historyOf := d.ID
	if d.Confirm == nil && (d.Form == nil || historyOf != 0) {
		history, err := h.svc.History(r.Context(), historyOf, segmentHistoryRows)
		if err != nil {
			h.LoadErr(r, "change history", err, &errs)
		}
		for _, c := range history {
			row := segmentHistoryRow{At: format.MsTime(c.ChangedAt), Who: c.ChangedBy, What: map[string]string{
				db.SegmentCreated: "created", db.SegmentUpdated: "changed", db.SegmentDeleted: "deleted"}[c.Action],
				Name: c.NewName, Old: describeStored(c.OldValue), New: describeStored(c.NewValue)}
			if c.Action == db.SegmentDeleted {
				row.Name = c.OldName
			} else if c.OldName != "" && c.OldName != c.NewName {
				row.OldName = c.OldName
			}
			if c.Action == db.SegmentUpdated && row.Old != row.New {
				row.Changes = []widget.Change{{Name: "Conditions", Old: row.Old, New: row.New}}
			}
			d.History = append(d.History, row)
		}
	}
	h.Render(w, r, status, h.WithErrors(h.View(r, "segments", d), errs))
}

func (h *Page) getPage(w http.ResponseWriter, r *http.Request) {
	d := segmentsData{Notice: segmentNotices[r.URL.Query().Get("done")]}
	var errs []string
	list, err := h.svc.List(r.Context())
	if err != nil {
		h.LoadErr(r, "segments", err, &errs)
	}
	for _, s := range list {
		row := segmentRow{ID: s.ID, Name: s.Name, Updated: format.MsTime(s.UpdatedAt), By: s.UpdatedBy, Words: "(can not be read)", Broken: s.Err != nil,
			EditURL: segmentURL(menu.PathSegments+"/edit", s.ID, "id"), CopyURL: segmentURL(menu.PathSegments+"/new", s.ID, "from")}
		if s.Err == nil {
			row.Words = segment.Describe(s.Definition.Root)
		}
		d.Rows = append(d.Rows, row)
	}
	h.renderSegments(w, r, http.StatusOK, d, errs)
}
