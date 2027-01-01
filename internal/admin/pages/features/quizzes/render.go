package quizzes

// Dựng danh sách quiz và lỗi.

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/quiz"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// quizCSP lets the browser load the images, which may be served from another
// origin than the page (PUBLIC_IMAGE_BASE_URL).
func (h *Page) quizCSP(w http.ResponseWriter) {
	u, err := url.Parse(h.svc.ThumbURL(1))
	if err != nil || u.Host == "" {
		return
	}
	w.Header().Set("Content-Security-Policy", sharedui.ContentPolicy+"; img-src 'self' "+u.Scheme+"://"+u.Host)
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

func (h *Page) quizFailed(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, quiz.ErrNotFound) {
		http.Error(w, "unknown quiz", http.StatusNotFound)
		return
	}
	h.Log.ErrorContext(r.Context(), "admin: quiz failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	http.Error(w, "something failed (see the log page)", http.StatusInternalServerError)
}
