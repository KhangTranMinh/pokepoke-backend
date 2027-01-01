//go:build !race

package segments_test

import (
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/seed"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
)

// Counting has to answer within 2 seconds with 50,000 events and 5,000
// accounts, with every kind of condition at once. On a laptop it takes a small
// fraction of that; the query plan itself is checked in internal/feature/crm/segment.
func TestSegments_FiftyThousandEventsCountInTime(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds 50,000 events")
	}
	const budget = 2 * time.Second
	e := server.NewEnv(t)
	seed.Events(t, e, 50_000) // 1,000 accounts with events and devices
	for _, q := range []string{
		`WITH RECURSIVE i(n) AS (SELECT 1000 UNION ALL SELECT n + 1 FROM i WHERE n < 4999)
INSERT INTO users (id, email, display_name, created_at) SELECT printf('0190c000-0000-7000-8000-%012d', n), printf('u%d@example.com', n), 'U', 1 FROM i`,
		`INSERT INTO credit_accounts (user_id, balance, updated_at) SELECT id, abs(random() % 100), 1 FROM users`,
	} {
		if _, err := e.DB.Write.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	c := e.Login(t)
	// 20 conditions, OR-ed, so that nothing is skipped for most accounts.
	form := url.Values{"csrf": {auth.CSRFToken(c.Value)}, "id": {"0"}, "revision": {"0"}, "name": {"x"}, "do": {"count"},
		"n.r.type": {"group"}, "n.r.match": {"any"}}
	conds := []url.Values{
		{"type": {"did"}, "event": {"screen:cart"}, "times": {"1000"}, "days": {"90"}},
		{"type": {"did"}, "event": {"cart_added"}, "times": {"50"}, "days": {"90"}},
		{"type": {"not_done"}, "event": {"app_opened"}, "days": {"90"}},
		{"type": {"plan"}, "op": {"is"}, "value": {"yearly"}},
		{"type": {"credit"}, "op": {"at_least"}, "number": {"99999"}},
		{"type": {"platform"}, "op": {"is"}, "value": {"ios"}},
		{"type": {"app_version"}, "op": {"below"}, "value": {"0.0.1"}},
		{"type": {"language"}, "op": {"is"}, "value": {"en"}},
		{"type": {"registered"}, "op": {"within_days"}, "number": {"1"}},
	}
	for i := range 20 {
		cond := conds[i%len(conds)]
		if i >= len(conds) {
			cond = conds[i%2] // the rest are the event conditions, the dearest ones
		}
		for k, v := range cond {
			form.Set("n.r."+strconv.Itoa(i)+"."+k, v[0])
		}
	}
	start := time.Now()
	rec := e.Do(http.MethodPost, "/admin/crm/segments", form, server.Cookie(c))
	took := time.Since(start)
	t.Logf("20 conditions, 5,000 accounts, 50,000 events (count + sample + page): %s", took)
	if rec.Code != http.StatusOK {
		t.Fatal(rec.Code, rec.Body.String())
	}
	server.MustContain(t, rec.Body.String(), "Who matches now", "<dt>Real accounts</dt>")
	if took > budget {
		t.Errorf("took %s, more than %s", took, budget)
	}
}
