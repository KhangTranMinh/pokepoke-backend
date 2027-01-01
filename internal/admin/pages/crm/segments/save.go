package segments

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/segment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

func badSegmentForm(w http.ResponseWriter) {
	http.Error(w, "bad form, start again from the Segments page", http.StatusBadRequest)
}

// postForm is every button of the edit form, and "back" of a confirmation.
func (h *Page) postForm(w http.ResponseWriter, r *http.Request) {
	if !h.CSRFForm(w, r) {
		return
	}
	id, revision, ok := form.PostedIDs(r)
	if !ok {
		badSegmentForm(w)
		return
	}
	do := r.PostFormValue("do")
	f := &segmentForm{ID: id, Revision: revision, Name: r.PostFormValue("name")}
	if id != 0 {
		f.CopyURL = segmentURL(menu.PathSegments+"/new", id, "from")
	}
	if do == "back" {
		def, err := segment.Decode(r.PostFormValue("definition"))
		if err != nil {
			badSegmentForm(w)
			return
		}
		f.Root = formNode(def.Root)
	} else if f.Root, ok = parseSegForm(r.PostForm); !ok {
		badSegmentForm(w)
		return
	}
	d, status := segmentsData{ID: id, Revision: revision, Form: f}, http.StatusOK
	var problems segment.ValidationError
	switch do {
	case "count", "back":
		var def segment.Definition
		if def, problems = f.Root.definition(); problems == nil {
			d.Count = h.countSegment(r, def)
		} else {
			status = http.StatusBadRequest
		}
	case "review":
		var def segment.Definition
		def, problems = f.Root.definition()
		f.Name = strings.TrimSpace(f.Name)
		if err := segment.ValidName(f.Name); err != nil {
			f.NameError = err.Error()
		}
		if problems != nil || f.NameError != "" {
			status = http.StatusBadRequest
			break
		}
		h.segmentReview(w, r, f, def)
		return
	default:
		f.Message = f.Root.change(do, r.PostForm)
	}
	f.Root.prepare(segRoot, problems)
	if status != http.StatusOK {
		f.Message = "Nothing was counted or saved: see the messages below."
	}
	h.renderSegments(w, r, status, d, nil)
}

// segmentReview is step one of saving: what will change, and what it matches.
func (h *Page) segmentReview(w http.ResponseWriter, r *http.Request, f *segmentForm, def segment.Definition) {
	encoded, err := def.Encode()
	if err != nil {
		h.segmentsFailed(w, r, err)
		return
	}
	nonce, err := form.NewNonce()
	if err != nil {
		h.segmentsFailed(w, r, err)
		return
	}
	back := func(status int) {
		f.Root.prepare(segRoot, nil)
		h.renderSegments(w, r, status, segmentsData{ID: f.ID, Revision: f.Revision, Form: f}, nil)
	}
	c := &form.Confirm{Title: "Create segment “" + f.Name + "”", Action: menu.PathSegments + "/apply"}
	oldName, oldWords := "", ""
	if f.ID != 0 {
		s, ok := h.storedSegment(w, r, strconv.FormatInt(f.ID, 10))
		if !ok {
			return
		}
		oldName = s.Name
		if s.Err == nil {
			oldWords = segment.Describe(s.Definition.Root)
			if old, err := s.Definition.Encode(); err == nil && old == encoded && s.Name == f.Name {
				f.Message = "Nothing to change: this is what is saved."
				back(http.StatusOK)
				return
			}
		}
		c.Title = "Save changes to “" + s.Name + "”"
	}
	// Only what differs; a new segment has both.
	for _, change := range []widget.Change{{Name: "Name", Old: oldName, New: f.Name}, {Name: "Conditions", Old: oldWords, New: segment.Describe(def.Root)}} {
		if change.Old != change.New {
			c.Changes = append(c.Changes, change)
		}
	}
	if count, err := h.svc.Count(r.Context(), def); err != nil {
		c.Note = "Could not count the accounts right now."
		h.Log.ErrorContext(r.Context(), "admin: segment count failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	} else {
		c.Note = strconv.FormatInt(count.Real, 10) + " real accounts match now, " + strconv.FormatInt(count.Push, 10) +
			" of them can receive a push. Demo accounts matching: " + strconv.FormatInt(count.Demo, 10) + " (never pushed)."
	}
	fields := []form.Field{{Name: "id", Value: strconv.FormatInt(f.ID, 10)}, {Name: "revision", Value: strconv.FormatInt(f.Revision, 10)}, {Name: "name", Value: f.Name}, {Name: "definition", Value: encoded}}
	c.Fields = append(slices.Clone(fields), form.Field{Name: "nonce", Value: nonce})
	h.renderSegments(w, r, http.StatusOK, segmentsData{Confirm: c, Back: append(fields, form.Field{Name: "do", Value: "back"})}, nil)
}

// postApply is step two of saving.
func (h *Page) postApply(w http.ResponseWriter, r *http.Request) {
	if !h.CSRFForm(w, r) {
		return
	}
	id, revision, ok := form.PostedIDs(r)
	nonce, name := r.PostFormValue("nonce"), r.PostFormValue("name")
	def, err := segment.Decode(r.PostFormValue("definition"))
	if !ok || err != nil || !form.ValidNonce(nonce) || segment.ValidName(name) != nil {
		badSegmentForm(w)
		return
	}
	result, first, err := h.runs.Do(r.Context(), nonce, func() (any, error) {
		// A double click cancels the first request: finish the work anyway.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Minute)
		defer cancel()
		rid := httpx.RequestIDFrom(ctx)
		saved, err := h.svc.Save(ctx, segment.Change{ID: id, Revision: revision, Name: name, Definition: def, Actor: h.Actor(ctx), RequestID: rid})
		if err == nil {
			h.Log.InfoContext(ctx, "admin: segment saved", "requestId", rid, "actor", h.Actor(ctx), "segmentId", saved)
		}
		return saved, err
	})
	refuse := func(message, nameError string) {
		f := &segmentForm{ID: id, Revision: revision, Name: name, Root: formNode(def.Root), Message: message, NameError: nameError}
		f.Root.prepare(segRoot, nil)
		h.renderSegments(w, r, http.StatusConflict, segmentsData{ID: id, Revision: revision, Form: f}, nil)
	}
	switch {
	case errors.Is(err, segment.ErrNameTaken):
		refuse("Nothing was saved.", "another segment already has this name")
	case errors.Is(err, segment.ErrStale):
		refuse("Nothing was saved: this segment was changed after you opened it. Open it again from the list to see the newest version.", "")
	case errors.Is(err, segment.ErrNotFound):
		refuse("Nothing was saved: this segment was deleted.", "")
	case errors.Is(err, segment.ErrTooMany):
		refuse("Nothing was saved: there are already "+strconv.Itoa(segment.MaxSegments)+" segments.", "")
	case err != nil:
		h.segmentsFailed(w, r, err)
	default:
		done := "saved"
		if !first {
			done = "duplicate"
		}
		saved, _ := result.(int64)
		http.Redirect(w, r, segmentURL(menu.PathSegments+"/edit", saved, "id")+"&done="+done, http.StatusSeeOther)
	}
}
