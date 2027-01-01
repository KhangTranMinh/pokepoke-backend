package quizzes

// Dữ liệu hiển thị trên trang.

import (
	"fmt"
	"net/http"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/quiz"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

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
