//go:build !race

package admin

import (
	"net/http"
	"testing"
	"time"
)

// seedEvents puts n events of the last 30 days into the database: visits of 10
// events, 1,000 accounts and their installations.
func (e *env) seedEvents(t *testing.T, n int) {
	t.Helper()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`WITH RECURSIVE i(n) AS (SELECT 0 UNION ALL SELECT n + 1 FROM i WHERE n < 999)
INSERT INTO users (id, email, display_name, created_at)
SELECT printf('0190c000-0000-7000-8000-%012d', n), printf('u%d@example.com', n), 'U', 1 FROM i`, nil},
		{`WITH RECURSIVE i(n) AS (SELECT 0 UNION ALL SELECT n + 1 FROM i WHERE n < 999)
INSERT INTO client_installations (installation_id, platform, flavor, app_version, build_number, os_version, device_model, locale, push_enabled, user_id, first_seen_at, last_seen_at)
SELECT printf('inst%04d-aaaa-bbbb-cccc-dddddddddddd', n), 'android', 'dev', '1', 1, '15', 'p', 'vi', 1, printf('0190c000-0000-7000-8000-%012d', n), 1, 1 FROM i`, nil},
		{`WITH RECURSIVE i(n) AS (SELECT 0 UNION ALL SELECT n + 1 FROM i WHERE n < ? - 1)
INSERT INTO events (id, user_id, installation_id, session_id, seq, name, source, properties, occurred_at, received_at)
SELECT printf('event%07d-aaaa-bbbb-cccc-dddddddd', n),
  printf('0190c000-0000-7000-8000-%012d', (n / 10) % 1000),
  printf('inst%04d-aaaa-bbbb-cccc-dddddddddddd', (n / 10) % 1000),
  printf('sess%07d-aaaa-bbbb-cccc-ddddddddd', n / 10), n % 10 + 1,
  CASE n % 10 WHEN 0 THEN 'app_opened' WHEN 3 THEN 'cart_added' WHEN 9 THEN 'reward_redeemed' ELSE 'screen_viewed' END, 'client',
  CASE WHEN n % 10 IN (0, 3, 9) THEN '{}' ELSE printf('{"screen":"%s"}', CASE (n / 7) % 7 WHEN 0 THEN 'home' WHEN 1 THEN 'rewards' WHEN 2 THEN 'cart' WHEN 3 THEN 'quiz' WHEN 4 THEN 'chat' WHEN 5 THEN 'details' ELSE 'profile' END) END,
  ? - (n / 10) * ? - (10 - n % 10) * 1000, 1
FROM i`, []any{n, e.clk.Now().UnixMilli(), (29 * 24 * time.Hour).Milliseconds() / int64(n/10)}},
	} {
		if _, err := e.db.Write.ExecContext(t.Context(), q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
}

// The page has to answer within 2 seconds with 50,000 events. Not built with
// the race detector, which slows the pure-Go SQLite some 30 times: `make test`
// runs it once more without. On a laptop each view takes about 0.1 s, so the
// bound leaves a wide margin for a slow machine.
func TestJourneys_FiftyThousandEventsAnswerInTime(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds 50,000 events")
	}
	const budget = 2 * time.Second
	e := newEnv(t)
	e.seedEvents(t, 50_000)
	c := e.login(t)
	for name, path := range map[string]string{
		"flow":   "/admin/journeys?from=2026-11-16&to=2026-12-15",
		"back":   "/admin/journeys?from=2026-11-16&to=2026-12-15&start=reward_redeemed&dir=back",
		"funnel": "/admin/journeys?view=funnel&from=2026-11-16&to=2026-12-15&s=screen%3Arewards&s=cart_added&s=screen%3Acart&s=reward_redeemed&s=app_opened&s=screen%3Ahome&window=30d",
		"user":   "/admin/journeys?view=user&from=2026-11-16&to=2026-12-15&user=0190c000-0000-7000-8000-000000000001",
	} {
		start := time.Now()
		rec := e.do(http.MethodGet, path, nil, cookie(c))
		took := time.Since(start)
		t.Logf("%s: %s, %d bytes", name, took, rec.Body.Len())
		if rec.Code != http.StatusOK {
			t.Fatal(name, rec.Code)
		}
		mustContain(t, rec.Body.String(), map[string]string{"flow": "<svg", "back": "Visit started", "funnel": "50000 events", "user": "<strong>Visit</strong>"}[name])
		if took > budget {
			t.Errorf("%s took %s, more than %s", name, took, budget)
		}
	}
}
