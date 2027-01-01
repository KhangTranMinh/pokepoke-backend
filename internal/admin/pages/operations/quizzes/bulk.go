package quizzes

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/quiz"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// bulkRequest is a checked bulk form: either named Pokémon or a count.
type bulkRequest struct {
	ids         []int64
	names       []string
	count       int
	countField  string
	listedField string
}

// bulkForm reads and checks the bulk form. false = it has answered.
func (h *Page) bulkForm(w http.ResponseWriter, r *http.Request) (bulkRequest, bool) {
	var b bulkRequest
	if !h.CSRFForm(w, r) {
		return b, false
	}
	b.countField = strings.TrimSpace(r.PostFormValue("count"))
	b.listedField = strings.TrimSpace(r.PostFormValue("list"))
	reject := func(msg string) (bulkRequest, bool) {
		h.renderQuizList(w, r, http.StatusBadRequest, quizzesData{FormError: msg, Count: b.countField, List: b.listedField})
		return b, false
	}
	catalog, err := h.svc.Catalog(r.Context())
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

// postBulkReview is step one of a bulk creation.
func (h *Page) postBulkReview(w http.ResponseWriter, r *http.Request) {
	b, ok := h.bulkForm(w, r)
	if !ok {
		return
	}
	nonce, err := form.NewNonce()
	if err != nil {
		h.quizFailed(w, r, err)
		return
	}
	what, n := strings.Join(b.names, ", "), len(b.ids)
	if n == 0 {
		what, n = "picked at random", b.count
	}
	h.renderQuizzes(w, r, http.StatusOK, quizzesData{Confirm: &form.Confirm{
		Title: "Create " + strconv.Itoa(n) + " quizzes", Action: menu.PathQuizzes + "/bulk/apply",
		Changes: []widget.Change{{Name: "Pokémon", Old: "-", New: what}},
		Note:    "They are created switched off, with suggested wrong names, for you to review. This can take a few seconds.",
		Fields:  []form.Field{{Name: "count", Value: strconv.Itoa(b.count)}, {Name: "list", Value: strings.Join(b.names, " ")}, {Name: "nonce", Value: nonce}},
	}}, nil)
}

func (h *Page) postBulkApply(w http.ResponseWriter, r *http.Request) {
	// A repeat must be answered before the form is checked again: after the
	// first run there may be nothing left to pick.
	if !h.CSRFForm(w, r) {
		return
	}
	nonce := r.PostFormValue("nonce")
	if !form.ValidNonce(nonce) {
		http.Error(w, "bad form, start again", http.StatusBadRequest)
		return
	}
	var b bulkRequest
	if !h.runs.Started(nonce) {
		var ok bool
		if b, ok = h.bulkForm(w, r); !ok {
			return
		}
	}
	_, first, err := h.runs.Do(r.Context(), nonce, func() (any, error) {
		// The work goes on when the browser gives up on the request (a double
		// click cancels the first one).
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), quizBulkBudget)
		defer cancel()
		res, err := h.svc.CreateBulk(ctx, b.ids, b.count)
		if err != nil {
			return nil, err
		}
		h.Log.InfoContext(ctx, "admin: quizzes created", "requestId", httpx.RequestIDFrom(ctx), "actor", h.Actor(ctx), "created", len(res.Created), "skipped", len(res.Skipped))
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
	http.Redirect(w, r, menu.PathQuizzes+"?"+done.Encode(), http.StatusSeeOther)
}
