// Package quizzes makes quizzes, shows each silhouette next to its answer and
// switches quizzes on and off (docs/design.md §8b). There is no way to edit a
// quiz: a wrong one is switched off. Every write has two steps; creating ones
// carry a nonce, so confirming twice creates once.
package quizzes

import (
	"context"
	"embed"
	"net/http"
	"strconv"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/quiz"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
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
