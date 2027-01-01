package quizzes

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// postSwitch is both steps of switching the ticked quizzes on or off. Switching
// is safe to repeat, so it needs no nonce.
func (h *Page) postSwitch(apply bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.CSRFForm(w, r) {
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
		var changes []widget.Change
		var targets []int64
		var fields []form.Field
		for _, raw := range ids {
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || id < 1 {
				http.Error(w, "unknown quiz", http.StatusBadRequest)
				return
			}
			s, err := h.svc.Stats(r.Context(), id)
			if err != nil {
				h.quizFailed(w, r, err)
				return
			}
			// "off" on a quiz waiting for review is a change too: it rejects it.
			if s.State() != to {
				changes = append(changes, widget.Change{Name: "#" + raw + " " + s.PokemonName, Old: quizStatePill(s.State()).Text, New: to})
				targets, fields = append(targets, id), append(fields, form.Field{Name: "id", Value: raw})
			}
		}
		back := menu.PathQuizzes
		if len(ids) == 1 {
			back += "?" + url.Values{"id": {ids[0]}}.Encode()
		}
		if !apply && len(changes) > 0 {
			h.renderQuizzes(w, r, http.StatusOK, quizzesData{Confirm: &form.Confirm{
				Title: fmt.Sprintf("Switch %d quizzes %s", len(changes), to), Action: menu.PathQuizzes + "/switch/apply", Changes: changes,
				Note:   "The change applies at once.",
				Fields: append(fields, form.Field{Name: "to", Value: to}),
			}}, nil)
			return
		}
		for _, id := range targets {
			if err := h.svc.SetEnabled(r.Context(), id, to == db.QuizOn); err != nil {
				h.quizFailed(w, r, err)
				return
			}
		}
		h.Log.InfoContext(r.Context(), "admin: quizzes switched", "requestId", httpx.RequestIDFrom(r.Context()), "actor", h.Actor(r.Context()), "to", to, "quizIds", targets)
		sep := "?"
		if strings.Contains(back, "?") {
			sep = "&"
		}
		http.Redirect(w, r, back+sep+"done=saved", http.StatusSeeOther)
	}
}
