package quizzes

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/quiz"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// quizDraft is the form of one new quiz.
type quizDraft struct {
	Pokemon string // answer name
	ID      int64
	Thumb   string
	Wrong   [quiz.WrongNames]string
	Taken   bool
	Error   string
}

// getNewPage is the form of one quiz about ?pokemon=, with suggested wrong names.
// Loading it again suggests other names.
func (h *Page) getNewPage(w http.ResponseWriter, r *http.Request) {
	catalog, err := h.svc.Catalog(r.Context())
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

func (h *Page) draft(p quiz.Candidate) *quizDraft {
	d := &quizDraft{Pokemon: p.Name, ID: p.ID, Taken: p.Taken}
	if p.Artwork {
		d.Thumb = h.svc.ThumbURL(p.ID)
	} else {
		d.Error = "The artwork of this Pokémon is not downloaded yet, so no silhouette can be drawn."
	}
	return d
}

// quizForm reads and checks the form of one quiz. false = it has answered.
func (h *Page) quizForm(w http.ResponseWriter, r *http.Request) (*quizDraft, []string, bool) {
	if !h.CSRFForm(w, r) {
		return nil, nil, false
	}
	catalog, err := h.svc.Catalog(r.Context())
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

// postReview is step one of one quiz.
func (h *Page) postReview(w http.ResponseWriter, r *http.Request) {
	d, wrong, ok := h.quizForm(w, r)
	if !ok {
		return
	}
	nonce, err := form.NewNonce()
	if err != nil {
		h.quizFailed(w, r, err)
		return
	}
	fields := []form.Field{{Name: "pokemon", Value: d.Pokemon}}
	for i, n := range wrong {
		fields = append(fields, form.Field{Name: "wrong" + strconv.Itoa(i+1), Value: n})
	}
	h.renderQuizzes(w, r, http.StatusOK, quizzesData{Confirm: &form.Confirm{
		Title: "Create a quiz about " + d.Pokemon, Action: menu.PathQuizzes + "/apply",
		Changes: []widget.Change{{Name: "Answer", Old: "-", New: d.Pokemon}, {Name: "Wrong names", Old: "-", New: strings.Join(wrong, ", ")}},
		Note:    "It is created switched off. You see the silhouette next and switch it on there.",
		Fields:  append(fields, form.Field{Name: "nonce", Value: nonce}),
	}}, nil)
}

func (h *Page) postApply(w http.ResponseWriter, r *http.Request) {
	d, wrong, ok := h.quizForm(w, r)
	if !ok {
		return
	}
	nonce := r.PostFormValue("nonce")
	if !form.ValidNonce(nonce) {
		http.Error(w, "bad form, start again", http.StatusBadRequest)
		return
	}
	res, first, err := h.runs.Do(r.Context(), nonce, func() (any, error) {
		return h.svc.Create(context.WithoutCancel(r.Context()), d.ID, wrong, false)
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
		h.Log.InfoContext(r.Context(), "admin: quiz created", "requestId", httpx.RequestIDFrom(r.Context()), "actor", h.Actor(r.Context()), "quizId", id)
	}
	http.Redirect(w, r, menu.PathQuizzes+"?"+url.Values{"id": {strconv.FormatInt(id, 10)}, "done": {done}}.Encode(), http.StatusSeeOther)
}
