// Package segments keeps the user groups of docs/design.md §13.8: a condition
// tree is edited with plain forms, counted without saving, and written in two
// steps (CSRF + one-use nonce). Only masked emails are shown.
package segments

import (
	"context"
	"embed"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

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

type segmentRow struct {
	Name, Words, By, EditURL, CopyURL string
	ID                                int64
	Broken                            bool
	Updated                           time.Time
}

type segmentForm struct {
	ID, Revision int64
	Name         string
	NameError    string
	Message      string // why a button did nothing, or why nothing was saved
	Root         *segNode
	CopyURL      string
}

type sampleRow struct {
	Name, Email, URL string
	Demo, Push       bool
}

type segmentCount struct {
	segment.Counts
	Words  string
	Sample []sampleRow
	Error  string
}

type segmentHistoryRow struct {
	At                time.Time
	Who, What         string
	Name, Old, New    string
	URL               string          // "" for a deleted segment
	Changes           []widget.Change // of the conditions, when a save changed them
	OldName, Renaming string
}

type segmentsData struct {
	CSRF, Notice string
	PushMeaning  string
	Rows         []segmentRow
	Form         *segmentForm
	Count        *segmentCount
	Confirm      *form.Confirm
	Back         []form.Field // the form to return to from a confirmation
	Unreadable   *segmentRow
	Revision, ID int64
	History      []segmentHistoryRow
	MaxEventDays int
}

var segmentNotices = map[string]string{
	"saved":     "Saved.",
	"deleted":   "Deleted.",
	"duplicate": "This form had already been sent, so nothing was done a second time.",
}

func segmentURL(path string, id int64, param string) string {
	return path + "?" + url.Values{param: {strconv.FormatInt(id, 10)}}.Encode()
}

func (h *Page) segmentsFailed(w http.ResponseWriter, r *http.Request, err error) {
	h.Log.ErrorContext(r.Context(), "admin: segments failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	http.Error(w, "something failed (see the log page)", http.StatusInternalServerError)
}

func describeStored(data string) string {
	if data == "" {
		return ""
	}
	d, err := segment.Decode(data)
	if err != nil {
		return "(can not be read)"
	}
	return segment.Describe(d.Root)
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

// count fills d.Count for the definition: the numbers and a few of the accounts.
func (h *Page) countSegment(r *http.Request, def segment.Definition) *segmentCount {
	out := &segmentCount{Words: segment.Describe(def.Root)}
	failed := func(err error) *segmentCount {
		h.Log.ErrorContext(r.Context(), "admin: segment count failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		out.Error = "Could not count (see the log page)."
		if errors.Is(err, context.DeadlineExceeded) {
			out.Error = "Counting took too long. Try fewer or narrower conditions."
		}
		return out
	}
	var err error
	if out.Counts, err = h.svc.Count(r.Context(), def); err != nil {
		return failed(err)
	}
	sample, err := h.svc.Sample(r.Context(), def, segmentSampleRows)
	if err != nil {
		return failed(err)
	}
	for _, m := range sample {
		out.Sample = append(out.Sample, sampleRow{Name: m.DisplayName, Email: format.MaskEmail(m.Email), Demo: m.Demo, Push: m.Push,
			URL: menu.PathJourneys + "?" + url.Values{"view": {"user"}, "user": {m.ID}}.Encode()})
	}
	return out
}

// storedSegment reads the segment of an id from a form or URL. false = it has
// answered.
func (h *Page) storedSegment(w http.ResponseWriter, r *http.Request, id string) (segment.Segment, bool) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err == nil {
		var s segment.Segment
		if s, err = h.svc.Get(r.Context(), n); err == nil {
			return s, true
		}
		if !errors.Is(err, segment.ErrNotFound) {
			h.segmentsFailed(w, r, err)
			return s, false
		}
	}
	http.Error(w, "no such segment", http.StatusNotFound)
	return segment.Segment{}, false
}

func (h *Page) getNewPage(w http.ResponseWriter, r *http.Request) {
	f := h.prefill(w, r)
	if f == nil {
		return
	}
	f.Root.prepare(segRoot, nil)
	d := segmentsData{Form: f}
	if len(f.Root.Items) > 0 {
		if def, problems := f.Root.definition(); problems == nil {
			d.Count = h.countSegment(r, def)
		}
	}
	h.renderSegments(w, r, http.StatusOK, d, nil)
}

// editData is the page of one saved segment.
func (h *Page) editData(r *http.Request, s segment.Segment, message string) segmentsData {
	d := segmentsData{ID: s.ID, Revision: s.Revision}
	if s.Err != nil {
		d.Unreadable = &segmentRow{Name: s.Name}
		return d
	}
	d.Form = &segmentForm{ID: s.ID, Revision: s.Revision, Name: s.Name, Root: formNode(s.Definition.Root), Message: message,
		CopyURL: segmentURL(menu.PathSegments+"/new", s.ID, "from")}
	d.Form.Root.prepare(segRoot, nil)
	d.Count = h.countSegment(r, s.Definition)
	return d
}

func (h *Page) getEditPage(w http.ResponseWriter, r *http.Request) {
	s, ok := h.storedSegment(w, r, r.URL.Query().Get("id"))
	if !ok {
		return
	}
	d := h.editData(r, s, "")
	d.Notice = segmentNotices[r.URL.Query().Get("done")]
	h.renderSegments(w, r, http.StatusOK, d, nil)
}
