package segments

import (
	"net/http"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/segment"
)

// prefill is the start of a new segment: empty, a copy, or the people who
// dropped out of a funnel (did=... not=... days=N). nil = it has answered.
func (h *Page) prefill(w http.ResponseWriter, r *http.Request) *segmentForm {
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
