package journey

// Dòng thời gian của một user: gom theo lượt dùng, gộp màn lặp liên tiếp, thời gian ở màn = đến màn kế tiếp.

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Moment is one line of a visit.
type Moment struct {
	At         time.Time
	Step       string
	Source     string
	Properties string
	Times      int           // consecutive views of the same screen merged into this line
	OnScreen   time.Duration // until the next other screen of the visit; 0 = not known
}

// Visit is the events of one usage session of one installation on the page, or
// ("" SessionID) server events that belong to no session.
type Visit struct {
	SessionID, Platform string
	From, To            time.Time
	Moments             []Moment // oldest first
}

// buildVisits groups one page of a timeline (newest first) into visits, the
// visit with the newest event first. keep filters by platform ("" = any).
func buildVisits(rows []db.TimelineEvent, platform string) []Visit {
	type group struct {
		rows     []db.TimelineEvent
		platform string
	}
	groups := map[visitKey]*group{}
	var order []visitKey
	var last visitKey
	n := 0
	for _, r := range rows {
		k := visitKey{r.SessionID, r.InstallationID}
		if r.SessionID == "" {
			// Server events outside a session: neighbours share a block.
			if last.session != "" || n == 0 {
				n++
			}
			k = visitKey{"", strconv.Itoa(n)}
		}
		last = visitKey{session: r.SessionID}
		g := groups[k]
		if g == nil {
			g = &group{}
			groups[k] = g
			order = append(order, k)
		}
		g.rows = append(g.rows, r)
		if r.Platform != "" {
			g.platform = r.Platform
		}
	}
	var out []Visit
	for _, k := range order {
		g := groups[k]
		if platform != "" && g.platform != platform {
			continue
		}
		slices.Reverse(g.rows)
		slices.SortStableFunc(g.rows, func(a, b db.TimelineEvent) int {
			return cmp.Or(cmp.Compare(a.OccurredAt, b.OccurredAt), cmp.Compare(a.Seq, b.Seq))
		})
		v := Visit{SessionID: k.session, Platform: g.platform}
		screen := -1 // index in v.Moments of the screen being looked at
		for _, r := range g.rows {
			m := Moment{At: time.UnixMilli(r.OccurredAt), Step: r.Name, Source: r.Source, Properties: r.Properties, Times: 1}
			if r.Name == events.ScreenViewed {
				m.Step = ScreenStep(screenOf(r.Properties))
				if i := len(v.Moments) - 1; i >= 0 && v.Moments[i].Step == m.Step {
					v.Moments[i].Times++
					continue
				}
				if screen >= 0 && v.Moments[screen].Step != m.Step && k.session != "" {
					v.Moments[screen].OnScreen = m.At.Sub(v.Moments[screen].At)
				}
				if screen < 0 || v.Moments[screen].Step != m.Step {
					screen = len(v.Moments)
				}
			}
			v.Moments = append(v.Moments, m)
		}
		v.From, v.To = time.UnixMilli(g.rows[0].OccurredAt), time.UnixMilli(g.rows[len(g.rows)-1].OccurredAt)
		out = append(out, v)
	}
	return out
}

// screenOf reads the screen of a screen_viewed.
func screenOf(properties string) string {
	var p struct {
		Screen string `json:"screen"`
	}
	_ = json.Unmarshal([]byte(properties), &p) // stored by the server from a checked value
	return p.Screen
}
