package journey_test

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/api/option"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/push"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time { return c.t }

type env struct {
	t   *testing.T
	db  *db.DB
	clk *fakeClock
	svc *journey.Service
	ev  *events.Service
}

func newEnv(t *testing.T, opts ...journey.Option) *env {
	t.Helper()
	d, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	clk := &fakeClock{t: time.Date(2026, 12, 25, 10, 30, 0, 0, time.UTC)}
	return &env{t: t, db: d, clk: clk, svc: journey.NewService(d, clk, opts...), ev: events.NewService(d, clk)}
}

func (e *env) count(query string, args ...any) int64 {
	e.t.Helper()
	var n int64
	if err := e.db.Read.QueryRowContext(e.t.Context(), query, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *env) user(id, email string) {
	e.t.Helper()
	if err := e.db.CreateUser(e.t.Context(), db.NewUser{ID: id, Email: email, DisplayName: id, CreatedAt: 1}); err != nil {
		e.t.Fatal(err)
	}
}

// ingest sends events of one installation and session like an app does.
func (e *env) ingest(userID, inst, session string, names ...string) {
	e.t.Helper()
	var batch []events.Incoming
	for i, n := range names {
		id := session + "-" + n + "-" + string(rune('a'+i)) + userID
		in := events.Incoming{ID: id, SentID: id, Name: n, SessionID: session, Seq: int64(i + 1), OccurredAt: e.clk.t.Add(time.Duration(i) * time.Second)}
		if s, ok := strings.CutPrefix(n, "screen:"); ok {
			in.Name, in.Properties = events.ScreenViewed, []byte(`{"screen":"`+s+`"}`)
		}
		batch = append(batch, in)
	}
	if _, err := e.ev.Ingest(e.t.Context(), userID, inst, batch); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) filter() journey.Filter {
	return journey.NewFilter(func(string) string { return "" }, e.clk.t)
}

func (e *env) funnel(steps ...string) []int {
	e.t.Helper()
	res, err := e.svc.Funnel(e.t.Context(), e.filter(), steps, time.Hour)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []int
	for _, s := range res.Steps {
		out = append(out, s.Actors)
	}
	return out
}

func TestSignedOutEventsAndDeletedAccounts(t *testing.T) {
	e := newEnv(t)
	e.user("u1", "a@example.com")
	// Signed out, then signed in within the same session: one person for both steps.
	e.ingest("", "inst", "s1", "app_opened")
	e.ingest("u1", "inst", "s1", "screen:home")
	// A visitor who never signs in counts as the installation.
	e.ingest("", "other", "s2", "app_opened", "screen:home")
	res, err := e.svc.Funnel(t.Context(), e.filter(), []string{"app_opened", "screen:home"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if res.Steps[0].Actors != 2 || res.Steps[1].Actors != 2 || res.Anonymous != 1 || res.Events != 4 {
		t.Fatalf("%+v %+v", res.Steps, res)
	}
	if _, err := e.db.DeleteUser(t.Context(), "u1"); err != nil {
		t.Fatal(err)
	}
	e.clk.t = e.clk.t.Add(journey.CacheTTL) // the cache holds the old numbers until then
	if got := e.funnel("app_opened", "screen:home"); got[0] != 1 || got[1] != 1 {
		t.Fatal("a deleted account and its events are gone", got)
	}
}

func TestCacheAndLimits(t *testing.T) {
	e := newEnv(t, journey.WithMaxRows(3))
	e.ingest("", "inst", "s1", "app_opened")
	first, err := e.svc.Flow(t.Context(), e.filter(), "app_opened", false)
	if err != nil {
		t.Fatal(err)
	}
	e.ingest("", "inst2", "s2", "app_opened", "screen:home", "screen:quiz", "screen:chatbot")
	again, err := e.svc.Flow(t.Context(), e.filter(), "app_opened", false)
	if err != nil || again.Visits != first.Visits || again.Truncated {
		t.Fatal("reused within 5 minutes", again, err)
	}
	e.clk.t = e.clk.t.Add(journey.CacheTTL)
	later, err := e.svc.Flow(t.Context(), e.filter(), "app_opened", false)
	if err != nil || !later.Truncated || later.Events != 3 {
		t.Fatal("only the newest 3 events", later.Computed, err)
	}
	if _, err := e.svc.Funnel(t.Context(), e.filter(), []string{"app_opened"}, time.Hour); err == nil {
		t.Fatal("a funnel needs 2 steps")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := e.svc.Flow(ctx, e.filter(), "screen:home", false); err == nil {
		t.Fatal("canceled")
	}
}

func TestTimelinePages(t *testing.T) {
	e := newEnv(t)
	e.user("u1", "a@example.com")
	err := e.db.InTx(t.Context(), func(tx *sql.Tx) error {
		for i := range journey.TimelineRows + 5 {
			// Pairs share a time: the cursor has to tell them apart.
			at := e.clk.t.Add(-time.Duration(i/2) * time.Second).UnixMilli()
			if _, err := db.InsertEventTx(t.Context(), tx, db.Event{ID: "e" + strings.Repeat("x", i), UserID: "u1", InstallationID: "i",
				SessionID: "s", Name: "app_opened", Source: "client", Properties: "{}", OccurredAt: at, ReceivedAt: at}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	first, err := e.svc.Timeline(t.Context(), "u1", e.filter(), nil)
	if err != nil || first.Older == nil {
		t.Fatal(first.Older, err)
	}
	rest, err := e.svc.Timeline(t.Context(), "u1", e.filter(), first.Older)
	if err != nil || rest.Older != nil {
		t.Fatal(rest.Older, err)
	}
	if n := len(first.Visits[0].Moments) + len(rest.Visits[0].Moments); n != journey.TimelineRows+5 {
		t.Fatal("every event once", n)
	}
	a, err := e.svc.Activity(t.Context(), "u1")
	if err != nil || a.LastOpen.UnixMilli() != e.clk.t.UnixMilli() || len(a.Devices) != 0 {
		t.Fatal(a, err)
	}
}

// txCounter counts write transactions and the events each added.
type txCounter struct {
	*db.DB
	mu    sync.Mutex
	grown []int64
}

func (c *txCounter) InTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	return c.DB.InTx(ctx, func(tx *sql.Tx) error {
		var before, after int64
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM events").Scan(&before); err != nil {
			return err
		}
		if err := fn(tx); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM events").Scan(&after); err != nil {
			return err
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.grown = append(c.grown, after-before)
		return nil
	})
}

const dump = `SELECT COALESCE(group_concat(x, ';'), '') FROM (
  SELECT id || COALESCE(user_id,'') || name || properties || occurred_at AS x FROM events ORDER BY id)`

func (e *env) dump() string {
	e.t.Helper()
	var s string
	if err := e.db.Read.QueryRowContext(e.t.Context(), dump).Scan(&s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

func TestDemoData(t *testing.T) {
	e := newEnv(t)
	store := &txCounter{DB: e.db}
	svc := journey.NewService(store, e.clk)
	e.user("real", "real@example.com")
	e.ingest("real", "real-inst", "s1", "app_opened")

	if _, err := svc.GenerateDemo(t.Context(), 7); !errors.Is(err, journey.ErrDemoSize) {
		t.Fatal(err)
	}
	made, err := svc.GenerateDemo(t.Context(), 100)
	if err != nil {
		t.Fatal(err)
	}
	have, err := svc.DemoCounts(t.Context())
	if err != nil || have != made || made.Users != 100 || made.Events < 1000 {
		t.Fatal(made, have, err)
	}
	if len(store.grown) < 3 {
		t.Fatal("written in several transactions", store.grown)
	}
	for _, n := range store.grown {
		if n > 1500 {
			t.Fatal("a transaction of", n, "events keeps other writers waiting")
		}
	}
	if _, err := svc.GenerateDemo(t.Context(), 100); !errors.Is(err, journey.ErrDemoExists) {
		t.Fatal(err)
	}
	for what, query := range map[string]string{
		"events in the future":        "SELECT COUNT(*) FROM events WHERE demo = 1 AND occurred_at > 1798194600000",
		"accounts with a way to sign": "SELECT COUNT(*) FROM users u WHERE demo = 1 AND (password_hash IS NOT NULL OR email NOT LIKE '%@demo.invalid' OR EXISTS (SELECT 1 FROM user_identities i WHERE i.user_id = u.id))",
		"devices with push on":        "SELECT COUNT(*) FROM client_installations WHERE demo = 1 AND push_enabled = 1",
		"balances off the ledger":     "SELECT COUNT(*) FROM credit_accounts a WHERE balance <> (SELECT SUM(amount) FROM credit_entries c WHERE c.user_id = a.user_id)",
	} {
		if n := e.count(query); n != 0 {
			t.Error(what, n)
		}
	}
	// A demo account can not be given a session or an identity.
	var demo string
	if err := e.db.Read.QueryRowContext(t.Context(), "SELECT id FROM users WHERE demo = 1 LIMIT 1").Scan(&demo); err != nil {
		t.Fatal(err)
	}
	if err := e.db.CreateSession(t.Context(), db.NewSession{ID: "x", UserID: demo, TokenHash: []byte("h"), Now: 1, ExpiresAt: 1 << 50}); err == nil {
		t.Fatal("a demo account signed in")
	}
	if _, err := e.db.Write.ExecContext(t.Context(), "INSERT INTO user_identities (provider, subject, user_id, email, created_at) VALUES ('google','s',?,'e',1)", demo); err == nil {
		t.Fatal("a demo account got an identity")
	}
	u, ok, err := e.db.GetUser(t.Context(), demo)
	if err != nil || !ok || !u.Demo {
		t.Fatal(u, ok, err)
	}
	// Every step of the ready funnels has someone, and the filter keeps real data apart.
	month := journey.NewFilter(func(k string) string { return map[string]string{"from": "2026-11-26"}[k] }, e.clk.t)
	for _, r := range journey.ReadyFunnels() {
		res, err := svc.Funnel(t.Context(), month, r.Steps, 30*24*time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if last := res.Steps[len(res.Steps)-1].Actors; last == 0 || res.Demo == 0 {
			t.Error(r.Key, res.Steps)
		}
	}
	month.Data = journey.DataReal
	onlyReal, err := svc.Flow(t.Context(), month, "app_opened", false)
	if err != nil || onlyReal.Visits != 1 {
		t.Fatal(onlyReal.Visits, err)
	}
	// The other admin numbers leave demo data out.
	stats, err := e.db.AdminUserStats(t.Context(), e.clk.t)
	if err != nil || stats.Users != 1 {
		t.Fatal(stats, err)
	}
	if n, err := e.db.CountActiveInstallations(t.Context(), 0); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if _, total, err := e.db.ListInstallations(t.Context(), "", "", 10, 0); err != nil || total != 0 {
		t.Fatal(total, err)
	}
	counts, err := e.db.EventCounts(t.Context(), 0, 0)
	if err != nil || len(counts) != 1 || counts[0].Week != 1 {
		t.Fatal(counts, err)
	}
	for _, f := range [][2]string{{"", ""}, {"app_opened", ""}, {"", "client"}} {
		rows, err := e.db.LatestEvents(t.Context(), f[0], f[1], 10)
		if err != nil || len(rows) != 1 {
			t.Fatal(f, len(rows), err)
		}
	}
	if per, err := e.db.NewUsersPerDay(t.Context(), 0); err != nil || len(per) != 1 {
		t.Fatal(per, err)
	}

	// The same day gives the same data again, after all of it went.
	before := e.dump()
	if err := svc.RemoveDemo(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"SELECT COUNT(*) FROM users", "SELECT COUNT(*) FROM events", "SELECT COUNT(*) FROM client_installations WHERE demo = 1",
	} {
		want := int64(1)
		if strings.Contains(q, "client_installations") {
			want = 0
		}
		if n := e.count(q); n != want {
			t.Fatal(q, n)
		}
	}
	if n := e.count("SELECT COUNT(*) FROM credit_entries") + e.count("SELECT COUNT(*) FROM credit_accounts"); n != 0 {
		t.Fatal("credit of demo accounts stayed", n)
	}
	if _, err := svc.GenerateDemo(t.Context(), 100); err != nil {
		t.Fatal(err)
	}
	if e.dump() != before {
		t.Fatal("not deterministic")
	}
}

// The only push path there is: the random Pokémon job to its topic through FCM
// HTTP v1. With demo data in the database it still sends one topic message and
// nothing to any device; there is no token to send to.
func TestDemoAccountsGetNoPush(t *testing.T) {
	e := newEnv(t)
	if _, err := e.svc.GenerateDemo(t.Context(), 100); err != nil {
		t.Fatal(err)
	}
	if err := e.db.ApplyCatalog(t.Context(), []db.CatalogItem{{ID: 25, Name: "pikachu"}}, 1); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var bodies []string
	fcm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"projects/p/messages/1"}`))
	}))
	defer fcm.Close()
	sender, err := push.NewFCMSender(t.Context(), "p", option.WithEndpoint(fcm.URL), option.WithoutAuthentication())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	job := &push.RandomPokemonJob{
		Repo: e.db, Sender: sender, Clock: &fakeClock{t: time.Date(2026, 12, 25, 12, 0, 1, 0, time.UTC)},
		Topics: []push.Topic{{Name: "random-pokemon-dev", Interval: 12 * time.Hour}}, Log: slog.New(slog.DiscardHandler),
		Wait: func(context.Context, time.Duration) error { cancel(); return context.Canceled },
	}
	job.Run(ctx)
	if len(bodies) != 1 || !strings.Contains(bodies[0], `"topic":"random-pokemon-dev"`) ||
		strings.Contains(bodies[0], `"token"`) || strings.Contains(bodies[0], `"condition"`) {
		t.Fatal(bodies)
	}
}
