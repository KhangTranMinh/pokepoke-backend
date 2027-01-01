package segments

// Trang tạo và sửa một nhóm, kèm số người đang thuộc nhóm.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/segment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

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
