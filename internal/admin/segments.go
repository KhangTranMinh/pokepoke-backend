package admin

// The Segments page keeps the user groups of docs/plan.md §13.8: a condition
// tree is edited with plain forms, counted without saving, and written in two
// steps (CSRF + one-use nonce). Only masked emails are shown.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/segment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

const (
	segmentsPath       = "/admin/segments"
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
	URL               string // "" for a deleted segment
	OldName, Renaming string
}

type segmentsData struct {
	CSRF, Notice string
	PushMeaning  string
	Rows         []segmentRow
	Form         *segmentForm
	Count        *segmentCount
	Confirm      *flagConfirm
	Back         []hiddenField // the form to return to from a confirmation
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

func (h *Handler) segmentsFailed(w http.ResponseWriter, r *http.Request, err error) {
	h.cfg.Log.ErrorContext(r.Context(), "admin: segments failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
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

func (h *Handler) renderSegments(w http.ResponseWriter, r *http.Request, status int, d segmentsData, errs []string) {
	d.CSRF, d.PushMeaning, d.MaxEventDays = h.sessionCSRF(r), segment.PushMeaning, segment.MaxEventDays
	historyOf := d.ID
	if d.Confirm == nil && (d.Form == nil || historyOf != 0) {
		history, err := h.cfg.Segments.History(r.Context(), historyOf, segmentHistoryRows)
		if err != nil {
			h.loadErr(r, "change history", err, &errs)
		}
		for _, c := range history {
			row := segmentHistoryRow{At: msTime(c.ChangedAt), Who: c.ChangedBy, What: map[string]string{
				db.SegmentCreated: "created", db.SegmentUpdated: "changed", db.SegmentDeleted: "deleted"}[c.Action],
				Name: c.NewName, Old: describeStored(c.OldValue), New: describeStored(c.NewValue)}
			if c.Action == db.SegmentDeleted {
				row.Name = c.OldName
			} else if c.OldName != "" && c.OldName != c.NewName {
				row.OldName = c.OldName
			}
			d.History = append(d.History, row)
		}
	}
	h.render(w, r, status, "segments", h.withErrors(h.page(r, "segments", d), errs))
}

func (h *Handler) segments(w http.ResponseWriter, r *http.Request) {
	d := segmentsData{Notice: segmentNotices[r.URL.Query().Get("done")]}
	var errs []string
	list, err := h.cfg.Segments.List(r.Context())
	if err != nil {
		h.loadErr(r, "segments", err, &errs)
	}
	for _, s := range list {
		row := segmentRow{ID: s.ID, Name: s.Name, Updated: msTime(s.UpdatedAt), By: s.UpdatedBy, Words: "(can not be read)", Broken: s.Err != nil,
			EditURL: segmentURL(segmentsPath+"/edit", s.ID, "id"), CopyURL: segmentURL(segmentsPath+"/new", s.ID, "from")}
		if s.Err == nil {
			row.Words = segment.Describe(s.Definition.Root)
		}
		d.Rows = append(d.Rows, row)
	}
	h.renderSegments(w, r, http.StatusOK, d, errs)
}

// count fills d.Count for the definition: the numbers and a few of the accounts.
func (h *Handler) countSegment(r *http.Request, def segment.Definition) *segmentCount {
	out := &segmentCount{Words: segment.Describe(def.Root)}
	failed := func(err error) *segmentCount {
		h.cfg.Log.ErrorContext(r.Context(), "admin: segment count failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		out.Error = "Could not count (see the log page)."
		if errors.Is(err, context.DeadlineExceeded) {
			out.Error = "Counting took too long. Try fewer or narrower conditions."
		}
		return out
	}
	var err error
	if out.Counts, err = h.cfg.Segments.Count(r.Context(), def); err != nil {
		return failed(err)
	}
	sample, err := h.cfg.Segments.Sample(r.Context(), def, segmentSampleRows)
	if err != nil {
		return failed(err)
	}
	for _, m := range sample {
		out.Sample = append(out.Sample, sampleRow{Name: m.DisplayName, Email: maskEmail(m.Email), Demo: m.Demo, Push: m.Push,
			URL: journeysPath + "?" + url.Values{"view": {viewUser}, "user": {m.ID}}.Encode()})
	}
	return out
}

// prefill is the start of a new segment: empty, a copy, or the people who
// dropped out of a funnel (did=... not=... days=N). nil = it has answered.
func (h *Handler) prefill(w http.ResponseWriter, r *http.Request) *segmentForm {
	q := r.URL.Query()
	f := &segmentForm{Root: &segNode{Type: segGroup, Match: segment.MatchAll}}
	if from := q.Get("from"); from != "" {
		s, ok := h.storedSegment(w, r, from)
		if !ok {
			return nil
		}
		if s.Err != nil {
			f.Message = "The conditions of that segment can not be read, so there is nothing to copy."
			return f
		}
		f.Name, f.Root = shortName(s.Name+" (copy)"), formNode(s.Definition.Root)
		return f
	}
	lost := q.Get("not")
	days, err := strconv.Atoi(q.Get("days"))
	if !slices.Contains(journey.Steps(), lost) || err != nil || days < 1 || days > segment.MaxEventDays {
		return f
	}
	for _, step := range q["did"] {
		if len(f.Root.Items) < journey.FunnelMaxSteps && slices.Contains(journey.Steps(), step) {
			f.Root.Items = append(f.Root.Items, formNode(segment.Node{Type: segment.TypeDid, Event: step, Times: 1, Days: days}))
		}
	}
	f.Root.Items = append(f.Root.Items, formNode(segment.Node{Type: segment.TypeNotDone, Event: lost, Days: days}))
	f.Name = shortName("Dropped before " + journey.Label(lost))
	f.Message = "Made from a funnel. This is a rule over the last " + strconv.Itoa(days) + " days that stays up to date, not the same people " +
		"as in the funnel: the order of the steps, the time limit and the platform filter are not applied, and visitors who never signed in are not accounts."
	return f
}

func shortName(s string) string {
	if utf8.RuneCountInString(s) <= segment.MaxName {
		return s
	}
	return string([]rune(s)[:segment.MaxName])
}

// storedSegment reads the segment of an id from a form or URL. false = it has
// answered.
func (h *Handler) storedSegment(w http.ResponseWriter, r *http.Request, id string) (segment.Segment, bool) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err == nil {
		var s segment.Segment
		if s, err = h.cfg.Segments.Get(r.Context(), n); err == nil {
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

func (h *Handler) segmentNew(w http.ResponseWriter, r *http.Request) {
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
func (h *Handler) editData(r *http.Request, s segment.Segment, message string) segmentsData {
	d := segmentsData{ID: s.ID, Revision: s.Revision}
	if s.Err != nil {
		d.Unreadable = &segmentRow{Name: s.Name}
		return d
	}
	d.Form = &segmentForm{ID: s.ID, Revision: s.Revision, Name: s.Name, Root: formNode(s.Definition.Root), Message: message,
		CopyURL: segmentURL(segmentsPath+"/new", s.ID, "from")}
	d.Form.Root.prepare(segRoot, nil)
	d.Count = h.countSegment(r, s.Definition)
	return d
}

func (h *Handler) segmentEdit(w http.ResponseWriter, r *http.Request) {
	s, ok := h.storedSegment(w, r, r.URL.Query().Get("id"))
	if !ok {
		return
	}
	d := h.editData(r, s, "")
	d.Notice = segmentNotices[r.URL.Query().Get("done")]
	h.renderSegments(w, r, http.StatusOK, d, nil)
}

// postedIDs reads id and revision; both 0 = a new segment.
func postedIDs(r *http.Request) (id, revision int64, ok bool) {
	var err1, err2 error
	id, err1 = strconv.ParseInt(r.PostFormValue("id"), 10, 64)
	revision, err2 = strconv.ParseInt(r.PostFormValue("revision"), 10, 64)
	return id, revision, err1 == nil && err2 == nil && id >= 0 && revision >= 0
}

func badSegmentForm(w http.ResponseWriter) {
	http.Error(w, "bad form, start again from the Segments page", http.StatusBadRequest)
}

// segmentPost is every button of the edit form, and "back" of a confirmation.
func (h *Handler) segmentPost(w http.ResponseWriter, r *http.Request) {
	if !h.csrfForm(w, r) {
		return
	}
	id, revision, ok := postedIDs(r)
	if !ok {
		badSegmentForm(w)
		return
	}
	do := r.PostFormValue("do")
	f := &segmentForm{ID: id, Revision: revision, Name: r.PostFormValue("name")}
	if id != 0 {
		f.CopyURL = segmentURL(segmentsPath+"/new", id, "from")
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
func (h *Handler) segmentReview(w http.ResponseWriter, r *http.Request, f *segmentForm, def segment.Definition) {
	encoded, err := def.Encode()
	if err != nil {
		h.segmentsFailed(w, r, err)
		return
	}
	nonce, err := newNonce()
	if err != nil {
		h.segmentsFailed(w, r, err)
		return
	}
	back := func(status int) {
		f.Root.prepare(segRoot, nil)
		h.renderSegments(w, r, status, segmentsData{ID: f.ID, Revision: f.Revision, Form: f}, nil)
	}
	c := &flagConfirm{Title: "Create segment “" + f.Name + "”", Action: segmentsPath + "/apply"}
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
	c.Changes = []appChange{{"Name", oldName, f.Name}, {"Conditions", oldWords, segment.Describe(def.Root)}}
	if count, err := h.cfg.Segments.Count(r.Context(), def); err != nil {
		c.Note = "Could not count the accounts right now."
		h.cfg.Log.ErrorContext(r.Context(), "admin: segment count failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	} else {
		c.Note = strconv.FormatInt(count.Real, 10) + " real accounts match now, " + strconv.FormatInt(count.Push, 10) +
			" of them can receive a push. Demo accounts matching: " + strconv.FormatInt(count.Demo, 10) + " (never pushed)."
	}
	fields := []hiddenField{{"id", strconv.FormatInt(f.ID, 10)}, {"revision", strconv.FormatInt(f.Revision, 10)}, {"name", f.Name}, {"definition", encoded}}
	c.Fields = append(slices.Clone(fields), hiddenField{"nonce", nonce})
	h.renderSegments(w, r, http.StatusOK, segmentsData{Confirm: c, Back: append(fields, hiddenField{"do", "back"})}, nil)
}

// segmentApply is step two of saving.
func (h *Handler) segmentApply(w http.ResponseWriter, r *http.Request) {
	if !h.csrfForm(w, r) {
		return
	}
	id, revision, ok := postedIDs(r)
	nonce, name := r.PostFormValue("nonce"), r.PostFormValue("name")
	def, err := segment.Decode(r.PostFormValue("definition"))
	if !ok || err != nil || !creditNonce.MatchString(nonce) || segment.ValidName(name) != nil {
		badSegmentForm(w)
		return
	}
	result, first, err := h.segmentRuns.do(r.Context(), nonce, func() (any, error) {
		// A double click cancels the first request: finish the work anyway.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Minute)
		defer cancel()
		rid := httpx.RequestIDFrom(ctx)
		saved, err := h.cfg.Segments.Save(ctx, segment.Change{ID: id, Revision: revision, Name: name, Definition: def, Actor: h.cfg.Username, RequestID: rid})
		if err == nil {
			h.cfg.Log.InfoContext(ctx, "admin: segment saved", "requestId", rid, "actor", h.cfg.Username, "segmentId", saved)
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
		http.Redirect(w, r, segmentURL(segmentsPath+"/edit", saved, "id")+"&done="+done, http.StatusSeeOther)
	}
}

func usedMessage(by []string) string {
	return "Not deleted: this segment is used by " + strings.Join(by, ", ") + "."
}

// segmentDelete is step one of deleting.
func (h *Handler) segmentDelete(w http.ResponseWriter, r *http.Request) {
	if !h.csrfForm(w, r) {
		return
	}
	s, ok := h.storedSegment(w, r, r.PostFormValue("id"))
	if !ok {
		return
	}
	by, err := h.cfg.Segments.UsedBy(r.Context(), s.ID)
	if err != nil {
		h.segmentsFailed(w, r, err)
		return
	}
	if len(by) > 0 {
		d := h.editData(r, s, usedMessage(by))
		h.renderSegments(w, r, http.StatusConflict, d, nil)
		return
	}
	nonce, err := newNonce()
	if err != nil {
		h.segmentsFailed(w, r, err)
		return
	}
	words := "(can not be read)"
	if s.Err == nil {
		words = segment.Describe(s.Definition.Root)
	}
	h.renderSegments(w, r, http.StatusOK, segmentsData{Confirm: &flagConfirm{
		Key: segmentURL(segmentsPath+"/edit", s.ID, "id"), Title: "Delete segment “" + s.Name + "”", Action: segmentsPath + "/delete/apply",
		Changes: []appChange{{"Name", s.Name, ""}, {"Conditions", words, ""}},
		Note:    "The accounts are not touched. The history keeps what the segment was.",
		Fields:  []hiddenField{{"id", strconv.FormatInt(s.ID, 10)}, {"revision", strconv.FormatInt(s.Revision, 10)}, {"nonce", nonce}},
	}}, nil)
}

// segmentDeleteApply is step two of deleting.
func (h *Handler) segmentDeleteApply(w http.ResponseWriter, r *http.Request) {
	if !h.csrfForm(w, r) {
		return
	}
	id, revision, ok := postedIDs(r)
	nonce := r.PostFormValue("nonce")
	if !ok || !creditNonce.MatchString(nonce) {
		badSegmentForm(w)
		return
	}
	_, first, err := h.segmentRuns.do(r.Context(), nonce, func() (any, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Minute)
		defer cancel()
		rid := httpx.RequestIDFrom(ctx)
		err := h.cfg.Segments.Delete(ctx, id, revision, h.cfg.Username, rid)
		if err == nil {
			h.cfg.Log.InfoContext(ctx, "admin: segment deleted", "requestId", rid, "actor", h.cfg.Username, "segmentId", id)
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
		http.Redirect(w, r, segmentsPath+"?done="+done, http.StatusSeeOther)
	}
}
