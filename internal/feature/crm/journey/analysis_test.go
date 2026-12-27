package journey

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// visit makes the events of one visit, one second apart from at. A step is
// "name" or "screen:x" or "name:kind".
func visit(user, session string, at int64, steps ...string) []db.JourneyEvent {
	var out []db.JourneyEvent
	for i, s := range steps {
		name, detail := s, ""
		if rest, ok := strings.CutPrefix(s, "screen:"); ok {
			name, detail = "screen_viewed", rest
		} else if n, kind, ok := strings.Cut(s, ":"); ok {
			name, detail = n, kind
		}
		out = append(out, db.JourneyEvent{
			UserID: user, InstallationID: "inst-" + session, SessionID: session, Seq: int64(i + 1),
			Name: name, Detail: detail, OccurredAt: at + int64(i)*1000, Platform: "android",
		})
	}
	return out
}

// columns writes a flow as "step=count" per column.
func columns(f *Flow) []string {
	var out []string
	for _, c := range f.Columns {
		var nodes []string
		for _, n := range c {
			name := n.Step
			switch n.Kind {
			case NodeOther:
				name = "other"
			case NodeEnd:
				name = "end"
			}
			nodes = append(nodes, name+"="+strconv.Itoa(n.Count))
		}
		out = append(out, strings.Join(nodes, " "))
	}
	return out
}

func concat(visits ...[]db.JourneyEvent) []db.JourneyEvent {
	var out []db.JourneyEvent
	for _, v := range visits {
		out = append(out, v...)
	}
	return out
}

func TestFlow(t *testing.T) {
	t.Run("consecutive repeats of a screen are one step and a visit ends in the end box", func(t *testing.T) {
		f := buildFlow(concat(
			visit("u", "a", 0, "app_opened", "screen:home", "screen:home", "screen:details", "screen:details", "screen:home"),
			visit("u", "b", 0, "app_opened", "screen:home"),
		), "app_opened", false, "")
		want := []string{"app_opened=2", "screen:home=2", "screen:details=1 end=1", "screen:home=1", "end=1"}
		if got := columns(f); !reflect.DeepEqual(got, want) || f.Visits != 2 {
			t.Fatalf("visits %d, columns %q", f.Visits, got)
		}
		wantLinks := []Link{{0, 0, 0, 2}, {1, 0, 0, 1}, {1, 0, 1, 1}, {2, 0, 0, 1}, {3, 0, 0, 1}}
		if !reflect.DeepEqual(f.Links, wantLinks) {
			t.Fatalf("links %v", f.Links)
		}
	})
	t.Run("at most five columns", func(t *testing.T) {
		f := buildFlow(visit("u", "a", 0, "app_opened", "screen:a", "screen:b", "screen:c", "screen:d", "screen:e", "screen:f"), "app_opened", false, "")
		if len(f.Columns) != FlowColumns {
			t.Fatal(columns(f))
		}
	})
	t.Run("the five biggest branches, the rest is other", func(t *testing.T) {
		var evs []db.JourneyEvent
		for i, n := range []int{7, 6, 5, 4, 3, 2, 1} {
			for j := range n {
				evs = append(evs, visit("u", strconv.Itoa(i)+"-"+strconv.Itoa(j), 0, "app_opened", "screen:s"+strconv.Itoa(i))...)
			}
		}
		got := columns(buildFlow(evs, "app_opened", false, ""))
		if want := "screen:s0=7 screen:s1=6 screen:s2=5 screen:s3=4 screen:s4=3 other=3"; got[1] != want || got[2] != "end=28" {
			t.Fatalf("%q", got)
		}
	})
	t.Run("reverse walks back from the first time", func(t *testing.T) {
		f := buildFlow(concat(
			visit("u", "a", 0, "app_opened", "screen:cart", "reward_redeemed", "screen:home", "reward_redeemed"),
			visit("u", "b", 0, "reward_redeemed"),
			visit("u", "c", 0, "app_opened"),
		), "reward_redeemed", true, "")
		want := []string{"reward_redeemed=2", "screen:cart=1 end=1", "app_opened=1", "end=1"}
		if got := columns(f); !reflect.DeepEqual(got, want) {
			t.Fatalf("%q", got)
		}
	})
	t.Run("a kind of payment is an anchor, and the platform filter and events outside a visit", func(t *testing.T) {
		ios := visit("u", "b", 0, "payment_created:topup", "screen:subscription")
		for i := range ios {
			ios[i].Platform = "ios"
		}
		evs := concat(visit("u", "a", 0, "payment_created:subscription_purchase", "screen:subscription"), ios,
			[]db.JourneyEvent{{UserID: "u", Name: "payment_created", Detail: "subscription_purchase"}})
		if f := buildFlow(evs, "payment_created:subscription_purchase", false, ""); f.Visits != 1 {
			t.Fatal(f.Visits)
		}
		if f := buildFlow(evs, "payment_created", false, "ios"); f.Visits != 1 {
			t.Fatal(f.Visits)
		}
		if f := buildFlow(nil, "app_opened", false, ""); f.Visits != 0 || f.Columns != nil {
			t.Fatal(f)
		}
	})
}

func counts(f *Funnel) []int {
	var out []int
	for _, s := range f.Steps {
		out = append(out, s.Actors)
	}
	return out
}

func TestFunnel(t *testing.T) {
	const never = 1 << 60
	steps := []string{"screen:rewards", "cart_added", "reward_redeemed"}
	run := func(evs []db.JourneyEvent, window time.Duration) []int {
		sortEvents(evs)
		return counts(buildFunnel(evs, steps, window, never, ""))
	}
	// sortEvents expects the query's newest-first order, so the fixtures are reversed by it twice: harmless.
	t.Run("in order, other events in between", func(t *testing.T) {
		got := run(concat(
			visit("ok", "a", 0, "screen:rewards", "screen:home", "cart_added", "reward_redeemed"),
			visit("wrong-order", "b", 0, "cart_added", "screen:rewards", "reward_redeemed"),
			visit("first-only", "c", 0, "screen:rewards"),
			visit("never-started", "d", 0, "cart_added", "reward_redeemed"),
		), time.Hour)
		if !reflect.DeepEqual(got, []int{3, 1, 1}) {
			t.Fatal(got)
		}
	})
	t.Run("the limit counts from step 1, across visits, to the millisecond", func(t *testing.T) {
		hour := time.Hour.Milliseconds()
		for _, c := range []struct {
			last int64
			want int
		}{{hour, 1}, {hour + 1, 0}} {
			got := run(concat(visit("u", "a", 0, "screen:rewards"), visit("u", "b", hour/2, "cart_added"),
				visit("u", "c", c.last, "reward_redeemed")), time.Hour)
			if !reflect.DeepEqual(got, []int{1, 1, c.want}) {
				t.Fatal(c.last, got)
			}
		}
	})
	t.Run("a later start gets a new chance", func(t *testing.T) {
		got := run(concat(visit("u", "a", 0, "screen:rewards"), visit("u", "b", 7_000_000, "screen:rewards", "cart_added", "reward_redeemed")), time.Hour)
		if !reflect.DeepEqual(got, []int{1, 1, 1}) {
			t.Fatal(got)
		}
	})
	t.Run("one event fills one step", func(t *testing.T) {
		evs := visit("u", "a", 0, "cart_added")
		got := counts(buildFunnel(evs, []string{"cart_added", "cart_added"}, time.Hour, never, ""))
		if !reflect.DeepEqual(got, []int{1, 0}) {
			t.Fatal(got)
		}
		got = counts(buildFunnel(visit("u", "a", 0, "cart_added", "cart_added"), []string{"cart_added", "cart_added"}, time.Hour, never, ""))
		if !reflect.DeepEqual(got, []int{1, 1}) {
			t.Fatal(got)
		}
	})
	t.Run("step 1 before the end of the range, later steps may follow after it", func(t *testing.T) {
		evs := concat(visit("in", "a", 0, "screen:rewards"), visit("in", "a2", 5000, "cart_added"), visit("late", "b", 5000, "screen:rewards", "cart_added"))
		sortEvents(evs)
		if got := counts(buildFunnel(evs, steps, time.Hour, 5000, "")); !reflect.DeepEqual(got, []int{1, 1, 0}) {
			t.Fatal(got)
		}
	})
	t.Run("people: an account once, a signed-out installation on its own, median of the gaps", func(t *testing.T) {
		evs := concat(
			visit("u1", "a", 0, "screen:rewards", "cart_added"),
			visit("u1", "b", 0, "screen:rewards", "cart_added"),
			visit("", "anon", 0, "screen:rewards", "screen:home", "screen:home", "cart_added"),
			[]db.JourneyEvent{{Name: "cart_added"}}, // neither account nor installation: nobody
		)
		f := buildFunnel(evs, steps, time.Hour, never, "")
		if f.Anonymous != 1 || !reflect.DeepEqual(counts(f), []int{2, 2, 0}) || f.Steps[1].Median != 2*time.Second {
			t.Fatalf("%+v", f)
		}
		if got := counts(buildFunnel(evs, steps, time.Hour, never, "ios")); !reflect.DeepEqual(got, []int{0, 0, 0}) {
			t.Fatal(got)
		}
	})
	t.Run("ready funnels use steps that exist", func(t *testing.T) {
		all := map[string]bool{}
		for _, s := range Steps() {
			all[s] = true
		}
		for _, r := range ReadyFunnels() {
			for _, s := range r.Steps {
				if !all[s] {
					t.Error(r.Key, s)
				}
			}
		}
	})
}

func TestVisits(t *testing.T) {
	row := func(session string, at, seq int64, name, props string) db.TimelineEvent {
		return db.TimelineEvent{ID: name, SessionID: session, InstallationID: "i", Seq: seq, Name: name, Properties: props, OccurredAt: at, Platform: "ios"}
	}
	screen := func(session string, at, seq int64, s string) db.TimelineEvent {
		return row(session, at, seq, "screen_viewed", `{"screen":"`+s+`"}`)
	}
	rows := []db.TimelineEvent{ // newest first
		row("", 90_000, 0, "subscription_renewed", "{}"),
		screen("b", 61_000, 2, "quiz"), row("b", 60_000, 1, "app_opened", "{}"),
		screen("a", 30_000, 5, "details"), screen("a", 20_000, 4, "home"), row("a", 15_000, 0, "quiz_answered", "{}"),
		screen("a", 10_000, 3, "home"), screen("a", 5_000, 2, "quiz"),
		row("", 1_000, 0, "payment_succeeded", "{}"),
	}
	got := buildVisits(rows, "")
	var lines []string
	for _, v := range got {
		line := v.SessionID + ":"
		for _, m := range v.Moments {
			line += " " + m.Step + "x" + strconv.Itoa(m.Times) + "/" + m.OnScreen.String()
		}
		lines = append(lines, line)
	}
	want := []string{
		": subscription_renewedx1/0s",
		"b: app_openedx1/0s screen:quizx1/0s",
		"a: screen:quizx1/5s screen:homex1/20s quiz_answeredx1/0s screen:homex1/0s screen:detailsx1/0s",
		": payment_succeededx1/0s",
	}
	// home at 10 s, an answer, home again at 20 s: two lines, one stay until details at 30 s.
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("%q", lines)
	}
	merged := buildVisits([]db.TimelineEvent{screen("a", 2000, 2, "home"), screen("a", 1000, 1, "home")}, "")
	if m := merged[0].Moments; len(m) != 1 || m[0].Times != 2 {
		t.Fatalf("%+v", m)
	}
	if v := buildVisits(rows, "android"); v != nil {
		t.Fatal(v)
	}
}

func TestNewFilter(t *testing.T) {
	now := time.Date(2026, 12, 25, 20, 0, 0, 0, time.UTC) // already the 26th in Vietnam
	for _, c := range []struct {
		name, from, to, wantFrom, wantTo string
		clamped                          bool
	}{
		{"default is the last 7 days", "", "", "2026-12-20", "2026-12-26", false},
		{"as asked", "2026-12-01", "2026-12-02", "2026-12-01", "2026-12-02", false},
		{"at most 30 days", "2026-01-01", "2026-12-02", "2026-11-03", "2026-12-02", true},
		{"back to front", "2026-12-09", "2026-12-02", "2026-12-02", "2026-12-02", true},
		{"nonsense", "x", "99999-01-01", "2026-12-20", "2026-12-26", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := NewFilter(func(k string) string {
				return map[string]string{"from": c.from, "to": c.to, "platform": "web", "data": "x"}[k]
			}, now)
			if f.From != c.wantFrom || f.To != c.wantTo || f.Clamped != c.clamped || f.Platform != "" || f.Data != "" {
				t.Fatalf("%+v", f)
			}
		})
	}
	since, until := Filter{From: "2026-12-02", To: "2026-12-02"}.Bounds()
	if since != time.Date(2026, 12, 1, 17, 0, 0, 0, time.UTC).UnixMilli() || until-since != 24*time.Hour.Milliseconds() {
		t.Fatal("a day starts at midnight in Vietnam", since, until)
	}
}
