package journeys

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
)

type funnelWindow struct {
	Key, Name string
	Length    time.Duration
}

var funnelWindows = []funnelWindow{
	{"1h", "1 hour", time.Hour}, {"1d", "1 day", 24 * time.Hour}, {"7d", "7 days", 7 * 24 * time.Hour}, {"30d", "30 days", 30 * 24 * time.Hour},
}

// journeyView is everything the URL says: the view, the filters and the place
// in it. Links and forms keep all of it.
type journeyView struct {
	View    string
	Filter  journey.Filter
	Start   string // flow: the chosen step
	Reverse bool
	Steps   []string // funnel
	Window  funnelWindow
	UserID  string
	Before  *journey.Cursor // timeline
}

func newJourneyView(q url.Values, now time.Time) journeyView {
	v := journeyView{
		View:    table.OneOf(q.Get("view"), viewFlow, viewFunnel, viewUser),
		Filter:  journey.NewFilter(q.Get, now),
		Start:   table.OneOf(q.Get("start"), journey.Steps()...),
		Reverse: q.Get("dir") == "back",
		Window:  funnelWindows[2],
		UserID:  q.Get("user"),
	}
	if v.View == "" {
		v.View = viewFlow
	}
	if v.Start == "" {
		v.Start = "app_opened"
	}
	for _, s := range q["s"] {
		if len(v.Steps) < journey.FunnelMaxSteps && slices.Contains(journey.Steps(), s) {
			v.Steps = append(v.Steps, s)
		}
	}
	if len(v.Steps) == 0 {
		v.Steps = journey.ReadyFunnels()[0].Steps
	}
	for _, w := range funnelWindows {
		if w.Key == q.Get("window") {
			v.Window = w
		}
	}
	if at, id, ok := strings.Cut(q.Get("before"), "."); ok && len(id) <= 64 {
		if n, err := strconv.ParseInt(at, 10, 64); err == nil && n > 0 {
			v.Before = &journey.Cursor{At: n, ID: id}
		}
	}
	return v
}

// Fields is the view as name / value pairs, for the URL and hidden inputs.
func (v journeyView) Fields() []form.Field {
	out := []form.Field{{Name: "view", Value: v.View}, {Name: "from", Value: v.Filter.From}, {Name: "to", Value: v.Filter.To}}
	add := func(name, value string) {
		if value != "" {
			out = append(out, form.Field{Name: name, Value: value})
		}
	}
	add("platform", v.Filter.Platform)
	add("data", v.Filter.Data)
	switch v.View {
	case viewFlow:
		add("start", v.Start)
		if v.Reverse {
			add("dir", "back")
		}
	case viewFunnel:
		for _, s := range v.Steps {
			add("s", s)
		}
		add("window", v.Window.Key)
	case viewUser:
		add("user", v.UserID)
		if v.Before != nil {
			add("before", strconv.FormatInt(v.Before.At, 10)+"."+v.Before.ID)
		}
	}
	return out
}

func (v journeyView) url(extra ...string) string {
	q := url.Values{}
	for _, f := range v.Fields() {
		q.Add(f.Name, f.Value)
	}
	for i := 0; i+1 < len(extra); i += 2 {
		q.Set(extra[i], extra[i+1])
	}
	return menu.PathJourneys + "?" + q.Encode()
}
