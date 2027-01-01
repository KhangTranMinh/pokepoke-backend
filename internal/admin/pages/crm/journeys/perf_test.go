//go:build !race

package journeys_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/seed"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
)

// The page has to answer within 2 seconds with 50,000 events. Not built with
// the race detector, which slows the pure-Go SQLite some 30 times: `make test`
// runs it once more without. On a laptop each view takes about 0.1 s, so the
// bound leaves a wide margin for a slow machine.
func TestJourneys_FiftyThousandEventsAnswerInTime(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds 50,000 events")
	}
	const budget = 2 * time.Second
	e := server.NewEnv(t)
	seed.Events(t, e, 50_000)
	c := e.Login(t)
	for name, path := range map[string]string{
		"flow":   "/admin/crm/journeys?from=2026-11-16&to=2026-12-15",
		"back":   "/admin/crm/journeys?from=2026-11-16&to=2026-12-15&start=reward_redeemed&dir=back",
		"funnel": "/admin/crm/journeys?view=funnel&from=2026-11-16&to=2026-12-15&s=screen%3Arewards&s=cart_added&s=screen%3Acart&s=reward_redeemed&s=app_opened&s=screen%3Ahome&window=30d",
		"user":   "/admin/crm/journeys?view=user&from=2026-11-16&to=2026-12-15&user=0190c000-0000-7000-8000-000000000001",
	} {
		start := time.Now()
		rec := e.Do(http.MethodGet, path, nil, server.Cookie(c))
		took := time.Since(start)
		t.Logf("%s: %s, %d bytes", name, took, rec.Body.Len())
		if rec.Code != http.StatusOK {
			t.Fatal(name, rec.Code)
		}
		server.MustContain(t, rec.Body.String(), map[string]string{"flow": "<svg", "back": "Visit started", "funnel": "50000 events", "user": "<strong>Visit</strong>"}[name])
		if took > budget {
			t.Errorf("%s took %s, more than %s", name, took, budget)
		}
	}
}
