package journeys

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/segment"
)

type funnelRow struct {
	N                 int
	Step              string
	Actors, Left      int
	OfFirst, OfBefore int // percent
	FromBefore        string
	SegmentURL        string // those who left, as a new segment; "" = none
}

type funnelView struct {
	journey.FunnelResult
	Rows  []funnelRow
	Ready []journeyTab
	Picks [][]form.Option // one select per possible step
}

func (h *Page) funnelView(r *http.Request, v journeyView, errs *[]string) *funnelView {
	out := &funnelView{}
	for _, f := range journey.ReadyFunnels() {
		to := v
		to.Steps = f.Steps
		out.Ready = append(out.Ready, journeyTab{Name: f.Name, URL: to.url(), Active: slices.Equal(f.Steps, v.Steps)})
	}
	for i := range journey.FunnelMaxSteps {
		selected, empty := "", "(no step)"
		if i < len(v.Steps) {
			selected = v.Steps[i]
		}
		if i < journey.FunnelMinSteps {
			empty = ""
		}
		out.Picks = append(out.Picks, form.Labelled(selected, empty, journey.Steps(), journey.Label))
	}
	if len(v.Steps) < journey.FunnelMinSteps {
		*errs = append(*errs, "funnel (choose at least 2 steps)")
		return out
	}
	res, err := h.svc.Funnel(r.Context(), v.Filter, v.Steps, v.Window.Length)
	if err != nil {
		h.LoadErr(r, "funnel", err, errs)
		return out
	}
	out.FunnelResult = res
	percent := func(n, of int) int {
		if of == 0 {
			return 0
		}
		return (n*100 + of/2) / of
	}
	before := 0
	for i, s := range res.Steps {
		row := funnelRow{N: i + 1, Step: journey.Label(s.Step), Actors: s.Actors, FromBefore: "-"}
		row.OfFirst = percent(s.Actors, res.Steps[0].Actors)
		if i > 0 {
			row.OfBefore, row.Left = percent(s.Actors, before), before-s.Actors
			if row.Left > 0 {
				row.SegmentURL = droppedURL(v, i, h.Clock.Now())
			}
			if s.Actors > 0 {
				row.FromBefore = format.HumanDuration(s.Median)
			}
		}
		before = s.Actors
		out.Rows = append(out.Rows, row)
	}
	return out
}

// droppedURL prefills a segment with those who did the steps before steps[i]
// and not steps[i], looking back as far as the first day of the funnel. "" when
// the same step comes earlier too: the two conditions would contradict.
func droppedURL(v journeyView, i int, now time.Time) string {
	if slices.Contains(v.Steps[:i], v.Steps[i]) {
		return ""
	}
	since, _ := v.Filter.Bounds()
	days := int((now.UnixMilli() - since + (24 * time.Hour).Milliseconds() - 1) / (24 * time.Hour).Milliseconds())
	q := url.Values{"not": {v.Steps[i]}, "days": {strconv.Itoa(max(1, min(days, segment.MaxEventDays)))}}
	for _, s := range v.Steps[:i] {
		if !slices.Contains(q["did"], s) {
			q.Add("did", s)
		}
	}
	return menu.PathSegments + "/new?" + q.Encode()
}
