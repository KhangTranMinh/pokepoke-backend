// Package quizzes makes quizzes, shows each silhouette next to its answer and
// switches quizzes on and off (docs/design.md §8b). There is no way to edit a
// quiz: a wrong one is switched off. Every write has two steps; creating ones
// carry a nonce, so confirming twice creates once.
package quizzes

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/quiz"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

//go:embed *.html
var files embed.FS

const (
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

// Deps is what the page needs.
type Deps struct {
	Quizzes Quizzes
}

// Page is the Quizzes page.
type Page struct {
	*sharedui.Screen
	svc  Quizzes
	runs form.OnceRuns // one run per submitted creation form
}

// NewPage parses the templates of the page.
func NewPage(site *sharedui.Site, d Deps) (*Page, error) {
	screen, err := site.Screen("quizzes", files, sharedui.Options{Columns: Columns()})
	if err != nil {
		return nil, err
	}
	return &Page{Screen: screen, svc: d.Quizzes}, nil
}

// Routes registers the routes of the page.
func (h *Page) Routes(handle sharedui.Handle) {
	handle("GET "+menu.PathQuizzes, h.getPage)
	handle("GET "+menu.PathQuizzes+"/new", h.getNewPage)
	handle("POST "+menu.PathQuizzes, h.postReview)
	handle("POST "+menu.PathQuizzes+"/apply", h.postApply)
	handle("POST "+menu.PathQuizzes+"/bulk", h.postBulkReview)
	handle("POST "+menu.PathQuizzes+"/bulk/apply", h.postBulkApply)
	handle("POST "+menu.PathQuizzes+"/switch", h.postSwitch(false))
	handle("POST "+menu.PathQuizzes+"/switch/apply", h.postSwitch(true))
}

type quizView struct {
	db.QuizStats
	At             time.Time
	Image, Thumb   string
	Options        []db.QuizOption
	Rate           string
	State          string
	Checked        bool
	StatePillValue widget.Pill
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
	Confirm *form.Confirm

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

func quizStatePill(state string) widget.Pill {
	switch state {
	case db.QuizOn:
		return widget.Pill{Tone: "ok", Text: "on"}
	case db.QuizNew:
		return widget.Pill{Tone: "warn", Text: "waiting for review"}
	}
	return widget.Pill{Text: "off"}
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
func (h *Page) quizCSP(w http.ResponseWriter) {
	u, err := url.Parse(h.svc.ThumbURL(1))
	if err != nil || u.Host == "" {
		return
	}
	w.Header().Set("Content-Security-Policy", sharedui.ContentPolicy+"; img-src 'self' "+u.Scheme+"://"+u.Host)
}

func (h *Page) quizView(r *http.Request, s db.QuizStats) (quizView, error) {
	_, options, err := h.svc.Get(r.Context(), s.ID)
	if err != nil {
		return quizView{}, err
	}
	return quizView{
		QuizStats: s, At: format.MsTime(s.CreatedAt), Options: options, Rate: correctRate(s.Answered, s.Correct),
		Image: h.svc.ImageURL(s.Quiz), Thumb: h.svc.ThumbURL(s.PokemonID),
		State: s.State(), StatePillValue: quizStatePill(s.State()),
	}, nil
}

// renderQuizzes fills what every view of the page needs and renders d.
func (h *Page) renderQuizzes(w http.ResponseWriter, r *http.Request, status int, d quizzesData, errs []string) {
	d.CSRF, d.Ready = h.SessionCSRF(r), h.svc.Ready()
	if d.Confirm == nil && d.Detail == nil {
		catalog, err := h.svc.Catalog(r.Context())
		if err != nil {
			h.LoadErr(r, "pokemon list", err, &errs)
		}
		d.Eligible = len(catalog.Eligible())
		for _, p := range catalog {
			d.Names = append(d.Names, p.Name)
		}
	}
	h.quizCSP(w)
	h.Render(w, r, status, h.WithErrors(h.View(r, "quizzes", d), errs))
}

// renderQuizList renders the forms and the table, newest first.
func (h *Page) renderQuizList(w http.ResponseWriter, r *http.Request, status int, d quizzesData) {
	q := r.URL.Query()
	var errs []string
	d.Filters = quizFilters
	d.StateFilter = table.OneOf(q.Get("state"), db.QuizNew, db.QuizOn, db.QuizOff)
	d.CheckAll = q.Get("check") == "all"
	if d.Count == "" {
		d.Count = "20"
	}
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64) // missing or bad = newest page
	rows, err := h.svc.Quizzes(r.Context(), before, d.StateFilter, quizListRows+1)
	if err != nil {
		h.LoadErr(r, "quizzes", err, &errs)
	}
	if len(rows) > quizListRows {
		rows = rows[:quizListRows]
		next := url.Values{"before": {strconv.FormatInt(rows[len(rows)-1].ID, 10)}}
		if d.StateFilter != "" {
			next.Set("state", d.StateFilter)
		}
		d.Older = menu.PathQuizzes + "?" + next.Encode()
	}
	if before > 0 {
		d.Newer = menu.PathQuizzes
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
	d.TickAll = menu.PathQuizzes + "?" + tick.Encode()
	for _, s := range rows {
		v, err := h.quizView(r, s)
		if err != nil {
			h.LoadErr(r, "quiz options", err, &errs)
			break
		}
		v.Checked = d.CheckAll
		d.Rows = append(d.Rows, v)
	}
	h.renderQuizzes(w, r, status, d, errs)
}

func (h *Page) getPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	d := quizzesData{Notice: quizNotices[q.Get("done")]}
	if raw := q.Get("id"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id < 1 {
			http.Error(w, "unknown quiz", http.StatusNotFound)
			return
		}
		s, err := h.svc.Stats(r.Context(), id)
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
		if res, ok := h.runs.Result(batch); ok {
			if bulk, ok := res.(quiz.BulkResult); ok {
				d.Bulk = &bulk
			}
		}
	}
	h.renderQuizList(w, r, http.StatusOK, d)
}

func (h *Page) quizFailed(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, quiz.ErrNotFound) {
		http.Error(w, "unknown quiz", http.StatusNotFound)
		return
	}
	h.Log.ErrorContext(r.Context(), "admin: quiz failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	http.Error(w, "something failed (see the log page)", http.StatusInternalServerError)
}
