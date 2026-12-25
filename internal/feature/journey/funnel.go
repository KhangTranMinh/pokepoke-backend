package journey

// Phễu: đếm NGƯỜI (không đếm lượt dùng). Người = user; sự kiện chưa có user thì người = bản cài.

import (
	"slices"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Limits of a funnel.
const (
	FunnelMinSteps = 2
	FunnelMaxSteps = 6
)

// FunnelStep is how far the actors got.
type FunnelStep struct {
	Step   string
	Actors int           // reached this step
	Median time.Duration // from the step before, of those who reached this one
}

// Funnel is the result: who reached each step, in order, within Window of their
// first step.
type Funnel struct {
	Steps  []FunnelStep
	Window time.Duration
	// Signed-out visitors (an installation, not an account) and demo actors
	// among those who reached step 1.
	Anonymous, Demo int
}

// chain is one attempt of an actor: when each step so far happened.
type chain struct {
	ok    bool
	times [FunnelMaxSteps]int64
}

type actorState struct {
	best     [FunnelMaxSteps]chain // per depth, the one that started last (most time left)
	reached  int                   // steps done by the first deepest chain
	times    [FunnelMaxSteps]int64
	platform bool // seen on the wanted platform
	demo     bool
}

// actorOf is who an event counts for: the account, else the installation.
func actorOf(e db.JourneyEvent) (id string, anonymous bool) {
	switch {
	case e.UserID != "":
		return e.UserID, false
	case e.InstallationID != "":
		return "i:" + e.InstallationID, true
	}
	return "", false
}

// buildFunnel walks events already sorted by sortEvents. Step 1 has to happen
// before startBefore; later steps within window of it. platform "" = any.
func buildFunnel(evs []db.JourneyEvent, steps []string, window time.Duration, startBefore int64, platform string) *Funnel {
	actors := map[string]*actorState{}
	anonymous := map[string]bool{}
	w := window.Milliseconds()
	for _, e := range evs {
		id, anon := actorOf(e)
		if id == "" {
			continue
		}
		a := actors[id]
		if a == nil {
			a = &actorState{}
			actors[id] = a
			anonymous[id] = anon
		}
		a.platform = a.platform || platform == "" || e.Platform == platform
		a.demo = a.demo || e.Demo
		// Deepest first, so that one event fills one step of a chain.
		for i := len(steps) - 1; i >= 0; i-- {
			if !matches(steps[i], e.Name, e.Detail) {
				continue
			}
			var c chain
			if i == 0 {
				if e.OccurredAt >= startBefore {
					continue
				}
				c.ok = true
			} else {
				c = a.best[i-1]
				if !c.ok || e.OccurredAt-c.times[0] > w {
					continue
				}
			}
			c.times[i] = e.OccurredAt
			if !a.best[i].ok || c.times[0] >= a.best[i].times[0] {
				a.best[i] = c
			}
			if i+1 > a.reached {
				a.reached, a.times = i+1, c.times
			}
		}
	}

	f := &Funnel{Steps: make([]FunnelStep, len(steps)), Window: window}
	gaps := make([][]int64, len(steps))
	for id, a := range actors {
		if a.reached == 0 || !a.platform {
			continue
		}
		if anonymous[id] {
			f.Anonymous++
		}
		if a.demo {
			f.Demo++
		}
		for i := range a.reached {
			f.Steps[i].Actors++
			if i > 0 {
				gaps[i] = append(gaps[i], a.times[i]-a.times[i-1])
			}
		}
	}
	for i, s := range steps {
		f.Steps[i].Step = s
		if g := gaps[i]; len(g) > 0 {
			slices.Sort(g)
			f.Steps[i].Median = time.Duration((g[(len(g)-1)/2]+g[len(g)/2])/2) * time.Millisecond
		}
	}
	return f
}
