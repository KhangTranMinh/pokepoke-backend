package segments

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/segment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

func usedMessage(by []string) string {
	return "Not deleted: this segment is used by " + strings.Join(by, ", ") + "."
}

// postDeleteReview is step one of deleting.
func (h *Page) postDeleteReview(w http.ResponseWriter, r *http.Request) {
	if !h.CSRFForm(w, r) {
		return
	}
	s, ok := h.storedSegment(w, r, r.PostFormValue("id"))
	if !ok {
		return
	}
	by, err := h.svc.UsedBy(r.Context(), s.ID)
	if err != nil {
		h.segmentsFailed(w, r, err)
		return
	}
	if len(by) > 0 {
		d := h.editData(r, s, usedMessage(by))
		h.renderSegments(w, r, http.StatusConflict, d, nil)
		return
	}
	nonce, err := form.NewNonce()
	if err != nil {
		h.segmentsFailed(w, r, err)
		return
	}
	words := "(can not be read)"
	if s.Err == nil {
		words = segment.Describe(s.Definition.Root)
	}
	h.renderSegments(w, r, http.StatusOK, segmentsData{Confirm: &form.Confirm{
		Key: segmentURL(menu.PathSegments+"/edit", s.ID, "id"), Title: "Delete segment “" + s.Name + "”", Action: menu.PathSegments + "/delete/apply",
		Changes: []widget.Change{{Name: "Name", Old: s.Name, New: ""}, {Name: "Conditions", Old: words, New: ""}},
		Note:    "The accounts are not touched. The history keeps what the segment was.",
		Fields:  []form.Field{{Name: "id", Value: strconv.FormatInt(s.ID, 10)}, {Name: "revision", Value: strconv.FormatInt(s.Revision, 10)}, {Name: "nonce", Value: nonce}},
	}}, nil)
}

// postDeleteApply is step two of deleting.
func (h *Page) postDeleteApply(w http.ResponseWriter, r *http.Request) {
	if !h.CSRFForm(w, r) {
		return
	}
	id, revision, ok := form.PostedIDs(r)
	nonce := r.PostFormValue("nonce")
	if !ok || !form.ValidNonce(nonce) {
		badSegmentForm(w)
		return
	}
	_, first, err := h.runs.Do(r.Context(), nonce, func() (any, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Minute)
		defer cancel()
		rid := httpx.RequestIDFrom(ctx)
		err := h.svc.Delete(ctx, id, revision, h.Actor(ctx), rid)
		if err == nil {
			h.Log.InfoContext(ctx, "admin: segment deleted", "requestId", rid, "actor", h.Actor(ctx), "segmentId", id)
		}
		return nil, err
	})
	var used segment.InUseError
	switch {
	case errors.As(err, &used) || errors.Is(err, segment.ErrStale):
		s, ok := h.storedSegment(w, r, strconv.FormatInt(id, 10))
		if !ok {
			return
		}
		message := "Not deleted: this segment was changed after you opened it. Check it and delete again."
		if used.By != nil {
			message = usedMessage(used.By)
		}
		h.renderSegments(w, r, http.StatusConflict, h.editData(r, s, message), nil)
	case errors.Is(err, segment.ErrNotFound):
		http.Error(w, "no such segment", http.StatusNotFound)
	case err != nil:
		h.segmentsFailed(w, r, err)
	default:
		done := "deleted"
		if !first {
			done = "duplicate"
		}
		http.Redirect(w, r, menu.PathSegments+"?done="+done, http.StatusSeeOther)
	}
}
