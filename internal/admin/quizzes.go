package admin

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/quiz"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// The Quizzes page makes quizzes, shows each silhouette next to its answer and
// switches quizzes on and off (docs/plan.md §8b). There is no way to edit a
// quiz: a wrong one is switched off. Every write has two steps; creating ones
// carry a nonce, so confirming twice creates once.

const (
	quizzesPath  = "/admin/quizzes"
	quizListRows = 50
	// quizBulkBudget bounds one bulk creation, well under the server's write
	// timeout (30 s), so the result still reaches the browser.
	quizBulkBudget = 20 * time.Second
)

// Quizzes makes and lists quizzes (implemented by *quiz.Service).
type Quizzes interface {
	Ready() bool
	Catalog(ctx context.Context) (quiz.Catalog, error)
	Create(ctx context.Context, pokemonID int64, wrong []string, enabled bool) (int64, error)
	CreateBulk(ctx context.Context, ids []int64, count int) (quiz.BulkResult, error)
	Get(ctx context.Context, id int64) (db.Quiz, []db.QuizOption, error)
	Stats(ctx context.Context, id int64) (db.QuizStats, error)
	Quizzes(ctx context.Context, beforeID int64, state string, limit int) ([]db.QuizStats, error)
	SetEnabled(ctx context.Context, id int64, enabled bool) error
	ImageURL(q db.Quiz) string
	ThumbURL(pokemonID int64) string
}

// onceRuns runs the work of a submitted form once per nonce. A repeat (double
// click, back button, reload) waits for the first run and gets its result.
// Kept in memory: a restart also ends every session, and with it every form.
type onceRuns struct {
	mu sync.Mutex
	m  map[string]*onceRun
}

type onceRun struct {
	done   chan struct{}
	result any
	err    error
}

// do returns the result of fn for key; first is false for a repeat. A failed
// run is forgotten, so the form can be sent again.
func (o *onceRuns) do(ctx context.Context, key string, fn func() (any, error)) (result any, first bool, err error) {
	o.mu.Lock()
	if o.m == nil {
		o.m = map[string]*onceRun{}
	}
	run, repeat := o.m[key]
	if !repeat {
		run = &onceRun{done: make(chan struct{})}
		o.m[key] = run
	}
	o.mu.Unlock()
	if repeat {
		select {
		case <-run.done:
			return run.result, false, run.err
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
	}
	defer close(run.done)
	run.result, run.err = fn()
	if run.err != nil {
		o.mu.Lock()
		delete(o.m, key)
		o.mu.Unlock()
	}
	return run.result, true, run.err
}

// started reports whether key is running or has succeeded.
func (o *onceRuns) started(key string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	_, ok := o.m[key]
	return ok
}

// result returns what the finished run of key returned.
func (o *onceRuns) result(key string) (any, bool) {
	o.mu.Lock()
	run, ok := o.m[key]
	o.mu.Unlock()
	if !ok {
		return nil, false
	}
	select {
	case <-run.done:
		return run.result, run.err == nil
	default:
		return nil, false
	}
}

type quizView struct {
	db.QuizStats
	At             time.Time
	Image, Thumb   string
	Options        []db.QuizOption
	Rate           string
	State          string
	Checked        bool
	StatePillValue pill
}

// quizDraft is the form of one new quiz.
type quizDraft struct {
	Pokemon string // answer name
	ID      int64
	Thumb   string
	Wrong   [quiz.WrongNames]string
	Taken   bool
	Error   string
}

type quizFilter struct{ Value, Label string }

type quizzesData struct {
	CSRF     string
	Ready    bool
	Notice   string
	Eligible int
	Names    []string // every Pokémon, for the suggestions of the inputs

	Draft   *quizDraft
	Detail  *quizView
	Confirm *flagConfirm

	// bulk form as typed
	Count, List, FormError string
	Bulk                   *quiz.BulkResult

	Filters      []quizFilter
	StateFilter  string
	CheckAll     bool
	TickAll      string // this same page with every row ticked
	Rows         []quizView
	Older, Newer string
}

var quizNotices = map[string]string{
	"created":   "Created, switched off. Check the silhouette and the names, then switch it on.",
	"duplicate": "This form had already been saved, so nothing was created a second time.",
	"saved":     "Saved. It is in effect now.",
}

var quizFilters = []quizFilter{{"", "All"}, {db.QuizNew, "Waiting for review"}, {db.QuizOn, "On"}, {db.QuizOff, "Switched off"}}

func quizStatePill(state string) pill {
	switch state {
	case db.QuizOn:
		return pill{Tone: "ok", Text: "on"}
	case db.QuizNew:
		return pill{Tone: "warn", Text: "waiting for review"}
	}
	return pill{Text: "off"}
}

// correctRate is the share of the players who got the quiz right.
func correctRate(answered, correct int64) string {
	if answered == 0 {
		return "-"
	}
	return fmt.Sprintf("%d %% (%d of %d)", (correct*100+answered/2)/answered, correct, answered)
}

// quizCSP lets the browser load the images, which may be served from another
// origin than the page (PUBLIC_IMAGE_BASE_URL).
func (h *Handler) quizCSP(w http.ResponseWriter) {
	u, err := url.Parse(h.cfg.Quizzes.ThumbURL(1))
	if err != nil || u.Host == "" {
		return
	}
	w.Header().Set("Content-Security-Policy", contentPolicy+"; img-src 'self' "+u.Scheme+"://"+u.Host)
}

func (h *Handler) quizView(r *http.Request, s db.QuizStats) (quizView, error) {
	_, options, err := h.cfg.Quizzes.Get(r.Context(), s.ID)
	if err != nil {
		return quizView{}, err
	}
	return quizView{
		QuizStats: s, At: msTime(s.CreatedAt), Options: options, Rate: correctRate(s.Answered, s.Correct),
		Image: h.cfg.Quizzes.ImageURL(s.Quiz), Thumb: h.cfg.Quizzes.ThumbURL(s.PokemonID),
		State: s.State(), StatePillValue: quizStatePill(s.State()),
	}, nil
}

// renderQuizzes fills what every view of the page needs and renders d.
func (h *Handler) renderQuizzes(w http.ResponseWriter, r *http.Request, status int, d quizzesData, errs []string) {
	d.CSRF, d.Ready = h.sessionCSRF(r), h.cfg.Quizzes.Ready()
	if d.Confirm == nil && d.Detail == nil {
		catalog, err := h.cfg.Quizzes.Catalog(r.Context())
		if err != nil {
			h.loadErr(r, "pokemon list", err, &errs)
		}
		d.Eligible = len(catalog.Eligible())
		for _, p := range catalog {
			d.Names = append(d.Names, p.Name)
		}
	}
	h.quizCSP(w)
	h.render(w, r, status, "quizzes", h.withErrors(h.page(r, "quizzes", d), errs))
}

// renderQuizList renders the forms and the table, newest first.
func (h *Handler) renderQuizList(w http.ResponseWriter, r *http.Request, status int, d quizzesData) {
	q := r.URL.Query()
	var errs []string
	d.Filters = quizFilters
	d.StateFilter = oneOf(q.Get("state"), db.QuizNew, db.QuizOn, db.QuizOff)
	d.CheckAll = q.Get("check") == "all"
	if d.Count == "" {
		d.Count = "20"
	}
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64) // missing or bad = newest page
	rows, err := h.cfg.Quizzes.Quizzes(r.Context(), before, d.StateFilter, quizListRows+1)
	if err != nil {
		h.loadErr(r, "quizzes", err, &errs)
	}
	if len(rows) > quizListRows {
		rows = rows[:quizListRows]
		next := url.Values{"before": {strconv.FormatInt(rows[len(rows)-1].ID, 10)}}
		if d.StateFilter != "" {
			next.Set("state", d.StateFilter)
		}
		d.Older = quizzesPath + "?" + next.Encode()
	}
	if before > 0 {
		d.Newer = quizzesPath
		if d.StateFilter != "" {
			d.Newer += "?state=" + d.StateFilter
		}
	}
	tick := url.Values{"check": {"all"}}
	if before > 0 {
		tick.Set("before", strconv.FormatInt(before, 10))
	}
	if d.StateFilter != "" {
		tick.Set("state", d.StateFilter)
	}
	d.TickAll = quizzesPath + "?" + tick.Encode()
	for _, s := range rows {
		v, err := h.quizView(r, s)
		if err != nil {
			h.loadErr(r, "quiz options", err, &errs)
			break
		}
		v.Checked = d.CheckAll
		d.Rows = append(d.Rows, v)
	}
	h.renderQuizzes(w, r, status, d, errs)
}

func (h *Handler) quizzes(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	d := quizzesData{Notice: quizNotices[q.Get("done")]}
	if raw := q.Get("id"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id < 1 {
			http.Error(w, "unknown quiz", http.StatusNotFound)
			return
		}
		s, err := h.cfg.Quizzes.Stats(r.Context(), id)
		if err != nil {
			h.quizFailed(w, r, err)
			return
		}
		v, err := h.quizView(r, s)
		if err != nil {
			h.quizFailed(w, r, err)
			return
		}
		d.Detail = &v
		h.renderQuizzes(w, r, http.StatusOK, d, nil)
		return
	}
	if batch := q.Get("batch"); batch != "" {
		if res, ok := h.quizRuns.result(batch); ok {
			if bulk, ok := res.(quiz.BulkResult); ok {
				d.Bulk = &bulk
			}
		}
	}
	h.renderQuizList(w, r, http.StatusOK, d)
}

func (h *Handler) quizFailed(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, quiz.ErrNotFound) {
		http.Error(w, "unknown quiz", http.StatusNotFound)
		return
	}
	h.cfg.Log.ErrorContext(r.Context(), "admin: quiz failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	http.Error(w, "something failed (see the log page)", http.StatusInternalServerError)
}

// quizNew is the form of one quiz about ?pokemon=, with suggested wrong names.
// Loading it again suggests other names.
func (h *Handler) quizNew(w http.ResponseWriter, r *http.Request) {
	catalog, err := h.cfg.Quizzes.Catalog(r.Context())
	if err != nil {
		h.quizFailed(w, r, err)
		return
	}
	input := r.URL.Query().Get("pokemon")
	p, ok := catalog.Find(input)
	if !ok {
		h.renderQuizList(w, r, http.StatusNotFound, quizzesData{FormError: "No Pokémon has this name or number: " + strconv.Quote(input)})
		return
	}
	wrong, err := catalog.Suggest(p)
	if err != nil {
		h.quizFailed(w, r, err)
		return
	}
	d := h.draft(p)
	copy(d.Wrong[:], wrong)
	h.renderQuizzes(w, r, http.StatusOK, quizzesData{Draft: d}, nil)
}

func (h *Handler) draft(p quiz.Candidate) *quizDraft {
	d := &quizDraft{Pokemon: p.Name, ID: p.ID, Taken: p.Taken}
	if p.Artwork {
		d.Thumb = h.cfg.Quizzes.ThumbURL(p.ID)
	} else {
		d.Error = "The artwork of this Pokémon is not downloaded yet, so no silhouette can be drawn."
	}
	return d
}

// quizForm reads and checks the form of one quiz. false = it has answered.
func (h *Handler) quizForm(w http.ResponseWriter, r *http.Request) (*quizDraft, []string, bool) {
	if !h.csrfForm(w, r) {
		return nil, nil, false
	}
	catalog, err := h.cfg.Quizzes.Catalog(r.Context())
	if err != nil {
		h.quizFailed(w, r, err)
		return nil, nil, false
	}
	answer, ok := catalog.Find(r.PostFormValue("pokemon"))
	if !ok {
		http.Error(w, "unknown pokemon", http.StatusBadRequest)
		return nil, nil, false
	}
	d := h.draft(answer)
	var wrong []string
	seen := map[string]bool{answer.Name: true}
	for i := range d.Wrong {
		typed := strings.TrimSpace(r.PostFormValue("wrong" + strconv.Itoa(i+1)))
		d.Wrong[i] = typed
		p, ok := catalog.Find(typed)
		switch {
		case !ok:
			d.Error = "Wrong name " + strconv.Itoa(i+1) + " is not a Pokémon in the list."
		case seen[p.Name]:
			d.Error = "The four names must all be different."
		default:
			d.Wrong[i], seen[p.Name] = p.Name, true
			wrong = append(wrong, p.Name)
		}
	}
	if d.Error != "" {
		h.renderQuizzes(w, r, http.StatusBadRequest, quizzesData{Draft: d}, nil)
		return nil, nil, false
	}
	return d, wrong, true
}

func newNonce() (string, error) {
	b := make([]byte, creditNonceLength)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// quizCreateReview is step one of one quiz.
func (h *Handler) quizCreateReview(w http.ResponseWriter, r *http.Request) {
	d, wrong, ok := h.quizForm(w, r)
	if !ok {
		return
	}
	nonce, err := newNonce()
	if err != nil {
		h.quizFailed(w, r, err)
		return
	}
	fields := []hiddenField{{"pokemon", d.Pokemon}}
	for i, n := range wrong {
		fields = append(fields, hiddenField{"wrong" + strconv.Itoa(i+1), n})
	}
	h.renderQuizzes(w, r, http.StatusOK, quizzesData{Confirm: &flagConfirm{
		Title: "Create a quiz about " + d.Pokemon, Action: quizzesPath + "/apply",
		Changes: []appChange{{"Answer", "-", d.Pokemon}, {"Wrong names", "-", strings.Join(wrong, ", ")}},
		Note:    "It is created switched off. You see the silhouette next and switch it on there.",
		Fields:  append(fields, hiddenField{"nonce", nonce}),
	}}, nil)
}

func (h *Handler) quizCreate(w http.ResponseWriter, r *http.Request) {
	d, wrong, ok := h.quizForm(w, r)
	if !ok {
		return
	}
	nonce := r.PostFormValue("nonce")
	if !creditNonce.MatchString(nonce) {
		http.Error(w, "bad form, start again", http.StatusBadRequest)
		return
	}
	res, first, err := h.quizRuns.do(r.Context(), nonce, func() (any, error) {
		return h.cfg.Quizzes.Create(context.WithoutCancel(r.Context()), d.ID, wrong, false)
	})
	switch {
	case errors.Is(err, quiz.ErrNoArtwork):
		d.Error = "The artwork of this Pokémon is not downloaded, so nothing was created."
	case errors.Is(err, quiz.ErrNoTransparency):
		d.Error = "The artwork has no transparent background, so nothing was created."
	case errors.Is(err, quiz.ErrNoImages), errors.Is(err, quiz.ErrUnknownPokemon), errors.Is(err, quiz.ErrInvalidNames):
		d.Error = "Nothing was created: " + err.Error()
	case err != nil:
		h.quizFailed(w, r, err)
		return
	}
	if err != nil {
		h.renderQuizzes(w, r, http.StatusBadRequest, quizzesData{Draft: d}, nil)
		return
	}
	id, ok := res.(int64)
	if !ok { // the nonce of a bulk form
		http.Error(w, "bad form, start again", http.StatusBadRequest)
		return
	}
	done := "created"
	if !first {
		done = "duplicate"
	} else {
		h.cfg.Log.InfoContext(r.Context(), "admin: quiz created", "requestId", httpx.RequestIDFrom(r.Context()), "actor", h.cfg.Username, "quizId", id)
	}
	http.Redirect(w, r, quizzesPath+"?"+url.Values{"id": {strconv.FormatInt(id, 10)}, "done": {done}}.Encode(), http.StatusSeeOther)
}

// bulkRequest is a checked bulk form: either named Pokémon or a count.
type bulkRequest struct {
	ids         []int64
	names       []string
	count       int
	countField  string
	listedField string
}

// bulkForm reads and checks the bulk form. false = it has answered.
func (h *Handler) bulkForm(w http.ResponseWriter, r *http.Request) (bulkRequest, bool) {
	var b bulkRequest
	if !h.csrfForm(w, r) {
		return b, false
	}
	b.countField = strings.TrimSpace(r.PostFormValue("count"))
	b.listedField = strings.TrimSpace(r.PostFormValue("list"))
	reject := func(msg string) (bulkRequest, bool) {
		h.renderQuizList(w, r, http.StatusBadRequest, quizzesData{FormError: msg, Count: b.countField, List: b.listedField})
		return b, false
	}
	catalog, err := h.cfg.Quizzes.Catalog(r.Context())
	if err != nil {
		h.quizFailed(w, r, err)
		return b, false
	}
	for _, typed := range strings.FieldsFunc(b.listedField, func(c rune) bool { return unicode.IsSpace(c) || c == ',' || c == ';' }) {
		p, ok := catalog.Find(typed)
		if !ok {
			return reject("No Pokémon has this name or number: " + strconv.Quote(typed))
		}
		if !slices.Contains(b.ids, p.ID) {
			b.ids, b.names = append(b.ids, p.ID), append(b.names, p.Name)
		}
	}
	if len(b.ids) > quiz.MaxBulk {
		return reject("At most " + strconv.Itoa(quiz.MaxBulk) + " Pokémon at a time.")
	}
	if len(b.ids) == 0 {
		n, err := strconv.Atoi(b.countField)
		if err != nil || n < 1 || n > quiz.MaxBulk {
			return reject("Give a number from 1 to " + strconv.Itoa(quiz.MaxBulk) + ", or a list of Pokémon.")
		}
		eligible := len(catalog.Eligible())
		if eligible == 0 {
			return reject("No Pokémon is left to pick: each one with artwork already has a quiz.")
		}
		b.count = min(n, eligible)
	}
	return b, true
}

// quizBulkReview is step one of a bulk creation.
func (h *Handler) quizBulkReview(w http.ResponseWriter, r *http.Request) {
	b, ok := h.bulkForm(w, r)
	if !ok {
		return
	}
	nonce, err := newNonce()
	if err != nil {
		h.quizFailed(w, r, err)
		return
	}
	what, n := strings.Join(b.names, ", "), len(b.ids)
	if n == 0 {
		what, n = "picked at random", b.count
	}
	h.renderQuizzes(w, r, http.StatusOK, quizzesData{Confirm: &flagConfirm{
		Title: "Create " + strconv.Itoa(n) + " quizzes", Action: quizzesPath + "/bulk/apply",
		Changes: []appChange{{"Pokémon", "-", what}},
		Note:    "They are created switched off, with suggested wrong names, for you to review. This can take a few seconds.",
		Fields:  []hiddenField{{"count", strconv.Itoa(b.count)}, {"list", strings.Join(b.names, " ")}, {"nonce", nonce}},
	}}, nil)
}

func (h *Handler) quizBulk(w http.ResponseWriter, r *http.Request) {
	// A repeat must be answered before the form is checked again: after the
	// first run there may be nothing left to pick.
	if !h.csrfForm(w, r) {
		return
	}
	nonce := r.PostFormValue("nonce")
	if !creditNonce.MatchString(nonce) {
		http.Error(w, "bad form, start again", http.StatusBadRequest)
		return
	}
	var b bulkRequest
	if !h.quizRuns.started(nonce) {
		var ok bool
		if b, ok = h.bulkForm(w, r); !ok {
			return
		}
	}
	_, first, err := h.quizRuns.do(r.Context(), nonce, func() (any, error) {
		// The work goes on when the browser gives up on the request (a double
		// click cancels the first one).
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), quizBulkBudget)
		defer cancel()
		res, err := h.cfg.Quizzes.CreateBulk(ctx, b.ids, b.count)
		if err != nil {
			return nil, err
		}
		h.cfg.Log.InfoContext(ctx, "admin: quizzes created", "requestId", httpx.RequestIDFrom(ctx), "actor", h.cfg.Username, "created", len(res.Created), "skipped", len(res.Skipped))
		return res, nil
	})
	if err != nil {
		h.quizFailed(w, r, err)
		return
	}
	done := url.Values{"state": {db.QuizNew}, "batch": {nonce}}
	if !first {
		done.Set("done", "duplicate")
	}
	http.Redirect(w, r, quizzesPath+"?"+done.Encode(), http.StatusSeeOther)
}

// quizSwitch is both steps of switching the ticked quizzes on or off. Switching
// is safe to repeat, so it needs no nonce.
func (h *Handler) quizSwitch(apply bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.csrfForm(w, r) {
			return
		}
		to := r.PostFormValue("to")
		ids := r.PostForm["id"]
		if to != db.QuizOn && to != db.QuizOff || len(ids) > quizListRows {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if len(ids) == 0 {
			h.renderQuizList(w, r, http.StatusBadRequest, quizzesData{FormError: "Tick at least one quiz first."})
			return
		}
		var changes []appChange
		var targets []int64
		var fields []hiddenField
		for _, raw := range ids {
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || id < 1 {
				http.Error(w, "unknown quiz", http.StatusBadRequest)
				return
			}
			s, err := h.cfg.Quizzes.Stats(r.Context(), id)
			if err != nil {
				h.quizFailed(w, r, err)
				return
			}
			// "off" on a quiz waiting for review is a change too: it rejects it.
			if s.State() != to {
				changes = append(changes, appChange{"#" + raw + " " + s.PokemonName, quizStatePill(s.State()).Text, to})
				targets, fields = append(targets, id), append(fields, hiddenField{"id", raw})
			}
		}
		back := quizzesPath
		if len(ids) == 1 {
			back += "?" + url.Values{"id": {ids[0]}}.Encode()
		}
		if !apply && len(changes) > 0 {
			h.renderQuizzes(w, r, http.StatusOK, quizzesData{Confirm: &flagConfirm{
				Title: fmt.Sprintf("Switch %d quizzes %s", len(changes), to), Action: quizzesPath + "/switch/apply", Changes: changes,
				Note:   "The change applies at once.",
				Fields: append(fields, hiddenField{"to", to}),
			}}, nil)
			return
		}
		for _, id := range targets {
			if err := h.cfg.Quizzes.SetEnabled(r.Context(), id, to == db.QuizOn); err != nil {
				h.quizFailed(w, r, err)
				return
			}
		}
		h.cfg.Log.InfoContext(r.Context(), "admin: quizzes switched", "requestId", httpx.RequestIDFrom(r.Context()), "actor", h.cfg.Username, "to", to, "quizIds", targets)
		sep := "?"
		if strings.Contains(back, "?") {
			sep = "&"
		}
		http.Redirect(w, r, back+sep+"done=saved", http.StatusSeeOther)
	}
}
