package segment

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

type fixedClock struct{ t time.Time }

func (c *fixedClock) Now() time.Time { return c.t }

// now is 2026-12-15 17:00 in Vietnam.
var now = time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)

const day = 24 * time.Hour

type fixture struct {
	t   testing.TB
	db  *db.DB
	clk *fixedClock
	s   *Service
}

func newFixture(t testing.TB, opts ...Option) *fixture {
	t.Helper()
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	clk := &fixedClock{now}
	return &fixture{t: t, db: d, clk: clk, s: NewService(d, clk, opts...)}
}

func (f *fixture) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Write.ExecContext(context.Background(), q, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) user(id string, created time.Time) {
	f.t.Helper()
	f.exec(`INSERT INTO users (id, email, display_name, created_at) VALUES (?, ?, ?, ?)`, id, id+"@example.com", "User "+id, created.UnixMilli())
}

func (f *fixture) demoUser(id string) {
	f.t.Helper()
	f.exec(`INSERT INTO users (id, email, display_name, created_at, demo) VALUES (?, ?, 'Demo', ?, 1)`, id, id+"@demo.invalid", now.Add(-day).UnixMilli())
}

func (f *fixture) device(user, install, platform, version, locale string, push bool, seen time.Time) {
	f.t.Helper()
	f.exec(`INSERT INTO client_installations (installation_id, platform, flavor, app_version, build_number, os_version, device_model, locale, push_enabled, user_id, first_seen_at, last_seen_at)
		VALUES (?, ?, 'dev', ?, 1, '1', 'm', ?, ?, ?, 1, ?)`, install, platform, version, locale, push, user, seen.UnixMilli())
	if platform == "android" {
		f.token(user, install)
	}
}

// token registers a push token in a session of the account; demo accounts can
// have neither.
func (f *fixture) token(user, install string) {
	f.t.Helper()
	var demo bool
	if err := f.db.Read.QueryRowContext(context.Background(), "SELECT demo FROM users WHERE id = ?", user).Scan(&demo); err != nil {
		f.t.Fatal(err)
	}
	if demo {
		return
	}
	f.exec(`INSERT INTO sessions (id, user_id, token_hash, created_at, last_used_at, expires_at) VALUES (?, ?, randomblob(32), 0, 0, ?)`,
		"s-"+install, user, now.Add(30*day).UnixMilli())
	f.exec(`INSERT INTO device_tokens (installation_id, user_id, session_id, token, created_at, updated_at) VALUES (?, ?, ?, ?, 0, 0)`,
		install, user, "s-"+install, "token-"+install)
}

var eventSeq int

func (f *fixture) event(user, name, props string, at time.Time) {
	f.t.Helper()
	eventSeq++
	f.exec(`INSERT INTO events (id, user_id, name, source, properties, occurred_at, received_at) VALUES (printf('ev%d', ?), ?, ?, 'server', ?, ?, ?)`,
		eventSeq, user, name, props, at.UnixMilli(), at.UnixMilli())
}

func (f *fixture) plan(user, planID, status string, periodEnd time.Time) {
	f.t.Helper()
	f.exec(`INSERT OR IGNORE INTO virtual_cards (id, number, holder, expiry_month, expiry_year, cvv, behaviour, initial_balance, balance, updated_at)
		VALUES (900, '9999999999999999', 'x', 1, 2099, '000', 'success', 0, 0, 1)`)
	f.exec(`INSERT INTO subscriptions (user_id, id, plan_id, status, anchor_at, period_no, period_start, period_end, due_at, card_id, card_last4, order_ref, created_at, updated_at)
		VALUES (?, ?, ?, ?, 1, 1, 1, ?, 1, 900, '9999', ?, 1, 1)`, user, "sub-"+user, planID, status, periodEnd.UnixMilli(), "o-"+user)
}

func (f *fixture) credit(user string, balance int) {
	f.t.Helper()
	f.exec(`INSERT INTO credit_accounts (user_id, balance, updated_at) VALUES (?, ?, 1)`, user, balance)
}

// members is the ids of the real members of root, read in pages of 2.
func (f *fixture) members(root Node) []string {
	f.t.Helper()
	ctx := context.Background()
	out, after := []string{}, ""
	for {
		page, err := f.s.Members(ctx, NewDefinition(root), f.clk.Now(), after, 2)
		if err != nil {
			f.t.Fatal(err)
		}
		for _, m := range page {
			out = append(out, m.ID)
			after = m.ID
		}
		if len(page) < 2 {
			return out
		}
	}
}

// expect checks the members of root, that the count agrees and that IsMember
// says the same about every account.
func (f *fixture) expect(root Node, want ...string) {
	f.t.Helper()
	got := f.members(root)
	if !slices.Equal(got, want) && len(got)+len(want) > 0 {
		f.t.Errorf("%s: members %v, want %v", Describe(root), got, want)
	}
	c, err := f.s.Count(context.Background(), NewDefinition(root))
	if err != nil {
		f.t.Fatal(err)
	}
	if c.Real != int64(len(got)) {
		f.t.Errorf("%s: count %d, %d members", Describe(root), c.Real, len(got))
	}
	rows, err := f.db.Read.QueryContext(context.Background(), `SELECT id FROM users`)
	if err != nil {
		f.t.Fatal(err)
	}
	var all []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			f.t.Fatal(err)
		}
		all = append(all, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		f.t.Fatal(err)
	}
	for _, id := range all {
		in, err := f.s.IsMember(context.Background(), NewDefinition(root), id)
		if err != nil {
			f.t.Fatal(err)
		}
		if in != slices.Contains(got, id) {
			f.t.Errorf("%s: IsMember(%s) = %v", Describe(root), id, in)
		}
	}
}

func all(items ...Node) Node { return Node{Match: MatchAll, Items: items} }
func or(items ...Node) Node  { return Node{Match: MatchAny, Items: items} }

func cond(typ, op, value string) Node { return Node{Type: typ, Op: op, Value: value} }
func number(typ, op string, n int) Node {
	return Node{Type: typ, Op: op, Number: n}
}
func did(event string, times, days int) Node {
	return Node{Type: TypeDid, Event: event, Times: times, Days: days}
}
func notDone(event string, days int) Node { return Node{Type: TypeNotDone, Event: event, Days: days} }

// people makes four accounts that differ in every attribute.
//
//	a: monthly, 0 credit, android 1.4.0 vi push on, registered 40 days ago
//	b: yearly (canceled, still running), 50 credit, ios 1.10.0 en, registered 3 days ago
//	c: canceled and over, 200 credit, android 1.9.0 vi push off (its older device is ios)
//	d: nothing at all
func people(t testing.TB) *fixture {
	f := newFixture(t)
	f.user("a", now.Add(-40*day))
	f.user("b", now.Add(-3*day))
	f.user("c", now.Add(-10*day))
	f.user("d", now.Add(-200*day))
	f.plan("a", "monthly", "active", now.Add(day))
	f.plan("b", "yearly", "canceled", now.Add(time.Millisecond))
	f.plan("c", "monthly", "canceled", now)
	f.credit("a", 0)
	f.credit("b", 50)
	f.credit("c", 200)
	f.device("a", "i-a", "android", "1.4.0", "vi", true, now)
	f.device("b", "i-b", "ios", "1.10.0", "en", true, now)
	f.device("c", "i-c-old", "ios", "2.0.0", "en", false, now.Add(-day))
	f.device("c", "i-c", "android", "1.9.0", "vi", false, now)
	return f
}

func TestSegment_EveryConditionType(t *testing.T) {
	f := people(t)
	vn := "2026-12-12" // b registered 2026-12-12 10:00 UTC = 17:00 in Vietnam
	for _, tt := range []struct {
		node Node
		want []string
	}{
		{cond(TypePlan, OpIs, "monthly"), []string{"a"}},
		{cond(TypePlan, OpIs, "yearly"), []string{"b"}},
		{cond(TypePlan, OpIs, PlanNone), []string{"c", "d"}},
		{cond(TypePlan, OpIsNot, "monthly"), []string{"b", "c", "d"}},
		{cond(TypePlan, OpIsNot, PlanNone), []string{"a", "b"}},
		{number(TypeCredit, OpAtLeast, 50), []string{"b", "c"}},
		{number(TypeCredit, OpAtMost, 50), []string{"a", "b"}}, // d has no credit account
		{number(TypeCredit, OpExactly, 0), []string{"a"}},
		{cond(TypePlatform, OpIs, "android"), []string{"a", "c"}},
		{cond(TypePlatform, OpIs, "ios"), []string{"b"}}, // c's iOS device is the older one
		{cond(TypePlatform, OpIsNot, "android"), []string{"b", "d"}},
		{cond(TypeAppVersion, OpAtLeast, "1.9.0"), []string{"b", "c"}}, // 1.10.0 is newer than 1.9.0
		{cond(TypeAppVersion, OpBelow, "1.9.0"), []string{"a"}},
		{cond(TypeAppVersion, OpExactly, "1.10.0"), []string{"b"}},
		{cond(TypeAppVersion, OpAtLeast, "9.0.0"), nil},
		{cond(TypeLanguage, OpIs, "vi"), []string{"a", "c"}},
		{cond(TypeLanguage, OpIsNot, "vi"), []string{"b", "d"}},
		{number(TypeRegistered, OpWithinDays, 10), []string{"b", "c"}},
		{number(TypeRegistered, OpOlderDays, 10), []string{"a", "d"}},
		{cond(TypeRegistered, OpOnOrAfter, vn), []string{"b"}},
		{cond(TypeRegistered, OpBefore, vn), []string{"a", "c", "d"}},
	} {
		f.expect(all(tt.node), tt.want...)
	}
}

func TestSegment_Events(t *testing.T) {
	f := newFixture(t)
	for _, u := range []string{"a", "b", "c"} {
		f.user(u, now.Add(-100*day))
	}
	since := now.Add(-7 * day)
	f.event("a", "cart_added", "{}", since) // exactly on the edge: inside
	f.event("a", "cart_added", "{}", now)
	f.event("b", "cart_added", "{}", since.Add(-time.Millisecond)) // outside
	f.event("b", "cart_added", "{}", now)
	f.event("b", "screen_viewed", `{"screen":"cart"}`, now)
	f.event("c", "screen_viewed", `{"screen":"home"}`, now)
	f.event("c", "payment_succeeded", `{"kind":"topup"}`, now)
	f.event("a", "payment_succeeded", `{"kind":"subscription_purchase"}`, now)

	f.expect(all(did("cart_added", 1, 7)), "a", "b")
	f.expect(all(did("cart_added", 2, 7)), "a")
	f.expect(all(did("cart_added", 2, 8)), "a", "b")
	f.expect(all(did("cart_added", 3, 8)))
	f.expect(all(did("screen:cart", 1, 7)), "b")
	f.expect(all(did("payment_succeeded", 1, 7)), "a", "c")
	f.expect(all(did("payment_succeeded:topup", 1, 7)), "c")
	f.expect(all(notDone("cart_added", 7)), "c")
	f.expect(all(notDone("screen:cart", 7)), "a", "c")
	f.expect(all(did("cart_added", 1, 7), notDone("screen:cart", 7)), "a")

	// The window moves with the clock.
	f.clk.t = now.Add(time.Millisecond)
	f.expect(all(did("cart_added", 2, 7)))
}

func TestSegment_VietnamMidnight(t *testing.T) {
	f := newFixture(t)
	midnight := time.Date(2026, 12, 14, 17, 0, 0, 0, time.UTC) // 2026-12-15 00:00 in Vietnam
	f.user("before", midnight.Add(-time.Millisecond))
	f.user("on", midnight)
	f.expect(all(cond(TypeRegistered, OpOnOrAfter, "2026-12-15")), "on")
	f.expect(all(cond(TypeRegistered, OpBefore, "2026-12-15")), "before")
}

func TestSegment_AndOrTruthTableAndNesting(t *testing.T) {
	f := newFixture(t)
	// Account "xyz": did x, y, z or not, for all 8 combinations.
	events := []string{"cart_added", "reward_redeemed", "quiz_answered"}
	var ids []string
	for m := range 8 {
		id := ""
		for i := range 3 {
			id += string("01"[m>>(2-i)&1])
		}
		ids = append(ids, id)
		f.user(id, now)
		for i, e := range events {
			if id[i] == '1' {
				f.event(id, e, "{}", now)
			}
		}
	}
	x, y, z := did(events[0], 1, 1), did(events[1], 1, 1), did(events[2], 1, 1)
	for name, tt := range map[string]struct {
		node Node
		in   func(x, y, z bool) bool
	}{
		"and":       {all(x, y, z), func(x, y, z bool) bool { return x && y && z }},
		"or":        {or(x, y, z), func(x, y, z bool) bool { return x || y || z }},
		"x and y|z": {all(x, or(y, z)), func(x, y, z bool) bool { return x && (y || z) }},
		"x or y&z":  {or(x, all(y, z)), func(x, y, z bool) bool { return x || y && z }},
		"3 deep":    {all(or(x, all(y, z)), or(z, x)), func(x, y, z bool) bool { return (x || y && z) && (z || x) }},
		"nested 3":  {or(all(x, or(y, z))), func(x, y, z bool) bool { return x && (y || z) }},
	} {
		var want []string
		for _, id := range ids {
			if tt.in(id[0] == '1', id[1] == '1', id[2] == '1') {
				want = append(want, id)
			}
		}
		t.Run(name, func(t *testing.T) {
			g := *f
			g.t = t
			g.expect(tt.node, want...)
		})
	}
}

func TestSegment_DemoAccountsAreCountedApartAndNeverPushed(t *testing.T) {
	f := people(t)
	f.demoUser("z")
	// Even a demo device with notifications on (the generator never makes one).
	f.device("z", "i-z", "android", "1.4.0", "vi", true, now)
	root := all(cond(TypePlatform, OpIs, "android"))
	c, err := f.s.Count(t.Context(), NewDefinition(root))
	if err != nil || c.Real != 2 || c.Demo != 1 || c.Push != 1 { // a only: c has notifications off
		t.Fatal(c, err)
	}
	f.expect(root, "a", "c") // never a demo account
	sample, err := f.s.Sample(t.Context(), NewDefinition(root), 10)
	if err != nil || len(sample) != 3 {
		t.Fatal(sample, err)
	}
	for _, m := range sample {
		if m.Push != (m.ID == "a") || m.Demo != (m.ID == "z") {
			t.Fatal(m)
		}
	}
	// A deleted account is gone from every number.
	f.exec(`DELETE FROM users WHERE id = 'a'`)
	f.expect(root, "c")
}

func TestSegment_StoredJSONIsCheckedWhenRead(t *testing.T) {
	good := `{"version":1,"root":{"match":"all","items":[{"type":"plan","op":"is","value":"monthly"}]}}`
	d, err := Decode(good)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := d.Encode(); err != nil || again != good {
		t.Fatal(again, err)
	}
	wrap := func(items string) string {
		return `{"version":1,"root":{"match":"all","items":[` + items + `]}}`
	}
	deep := `{"type":"plan","op":"is","value":"none"}`
	for range MaxDepth + 1 {
		deep = `{"match":"all","items":[` + deep + `]}`
	}
	many := strings.TrimSuffix(strings.Repeat(`{"type":"plan","op":"is","value":"none"},`, MaxConditions+1), ",")
	groups := strings.TrimSuffix(strings.Repeat(`{"match":"all","items":[{"type":"plan","op":"is","value":"none"}]},`, MaxGroups), ",")
	for name, text := range map[string]string{
		"not json":            `{`,
		"trailing text":       good + `{}`,
		"new version":         strings.Replace(good, `"version":1`, `"version":2`, 1),
		"no version":          `{"root":{"match":"all","items":[]}}`,
		"unknown field":       strings.Replace(good, `"op"`, `"sql":"1=1","op"`, 1),
		"unknown type":        wrap(`{"type":"sql","value":"1=1"}`),
		"unknown op":          wrap(`{"type":"plan","op":">","value":"monthly"}`),
		"unknown value":       wrap(`{"type":"plan","op":"is","value":"' OR 1=1 --"}`),
		"unknown event":       wrap(`{"type":"did","event":"x'; DROP TABLE users; --","times":1,"days":1}`),
		"unknown match":       `{"version":1,"root":{"match":"xor","items":[{"type":"plan","op":"is","value":"none"}]}}`,
		"empty top group":     `{"version":1,"root":{"match":"all","items":[]}}`,
		"empty inner group":   wrap(`{"match":"any"}`),
		"condition as root":   `{"version":1,"root":{"type":"plan","op":"is","value":"none"}}`,
		"too deep":            `{"version":1,"root":` + deep + `}`,
		"too many conditions": wrap(many),
		"too many groups":     wrap(groups),
		"version with sql":    wrap(`{"type":"app_version","op":"at_least","value":"1.0.0' OR '1"}`),
		"version suffix":      wrap(`{"type":"app_version","op":"at_least","value":"1.0.0-beta"}`),
		"bad date":            wrap(`{"type":"registered","op":"before","value":"2026-13-01"}`),
		"older than kept":     wrap(`{"type":"did","event":"cart_added","times":1,"days":91}`),
		"no days":             wrap(`{"type":"not_done","event":"cart_added"}`),
		"zero times":          wrap(`{"type":"did","event":"cart_added","days":1}`),
		"times too big":       wrap(`{"type":"did","event":"cart_added","times":1001,"days":1}`),
		"negative credit":     wrap(`{"type":"credit","op":"at_least","number":-1}`),
		"extra field":         wrap(`{"type":"plan","op":"is","value":"none","days":1}`),
		"items on condition":  wrap(`{"type":"plan","op":"is","value":"none","items":[]}`),
	} {
		if _, err := Decode(text); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Decode(wrap(`{"type":"did","event":"cart_added","times":1,"days":90}`)); err != nil {
		t.Fatal("90 days are kept", err)
	}

	// An unreadable stored segment is listed with its error, never run.
	f := newFixture(t)
	f.exec(`INSERT INTO segments (name, definition, created_at, created_by, updated_at, updated_by) VALUES ('future', '{"version":9}', 1, 'a', 1, 'a')`)
	got, err := f.s.Get(t.Context(), 1)
	if err != nil || !errors.Is(got.Err, ErrUnreadable) {
		t.Fatal(got, err)
	}
	var invalid ValidationError
	if _, err := f.s.Count(t.Context(), got.Definition); !errors.As(err, &invalid) {
		t.Fatal("counted", err)
	}
}

func TestSegment_SaveChangeDeleteAndHistory(t *testing.T) {
	var used []string
	f := newFixture(t, WithUsage(func(context.Context, *sql.Tx, int64) ([]string, error) { return used, nil }))
	ctx := t.Context()
	name := `Robert'); DROP TABLE segments; -- "%_` + "`" + `<b>`
	c := Change{Name: name, Definition: NewDefinition(all(cond(TypePlan, OpIs, "monthly"))), Actor: "admin", RequestID: "r"}
	id, err := f.s.Save(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.s.Get(ctx, id)
	if err != nil || got.Name != name || got.Revision != 1 || got.Err != nil {
		t.Fatal(got, err)
	}
	if _, err := f.s.Save(ctx, Change{Name: strings.ToUpper(name), Definition: c.Definition}); !errors.Is(err, ErrNameTaken) {
		t.Fatal(err)
	}
	// Saving the same again writes nothing.
	c.ID, c.Revision = id, 1
	if _, err := f.s.Save(ctx, c); err != nil {
		t.Fatal(err)
	}
	c.Name = "payers"
	if _, err := f.s.Save(ctx, c); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Save(ctx, c); !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
	if err := f.s.Delete(ctx, id, 1, "admin", "r"); !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
	used = []string{"campaign “Win back”"}
	var inUse InUseError
	if err := f.s.Delete(ctx, id, 2, "admin", "r"); !errors.As(err, &inUse) || len(inUse.By) != 1 {
		t.Fatal(err)
	}
	if by, err := f.s.UsedBy(ctx, id); err != nil || len(by) != 1 {
		t.Fatal(by, err)
	}
	used = nil
	if err := f.s.Delete(ctx, id, 2, "other", "r"); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Delete(ctx, id, 2, "other", "r"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := f.s.Save(ctx, c); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	h, err := f.s.History(ctx, id, 10)
	if err != nil || len(h) != 3 || h[0].Action != db.SegmentDeleted || h[0].ChangedBy != "other" || h[1].OldName != name || h[2].Action != db.SegmentCreated {
		t.Fatal(h, err)
	}
	for _, bad := range []string{"", "  ", strings.Repeat("é", MaxName+1), "a\nb", "a\x00"} {
		if _, err := f.s.Save(ctx, Change{Name: bad, Definition: c.Definition}); err == nil {
			t.Errorf("name %q saved", bad)
		}
	}
	if _, err := f.s.Members(ctx, c.Definition, now, "", MaxPage+1); err == nil {
		t.Fatal("unbounded page")
	}
}

func TestSegment_EventConditionsUseTheUserIndex(t *testing.T) {
	f := newFixture(t)
	q, err := compile(NewDefinition(all(did("screen:cart", 3, 30))), now, nil)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := f.db.Read.QueryContext(t.Context(), "EXPLAIN QUERY PLAN SELECT u.id FROM users u WHERE "+q.Where, q.Args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	plan := ""
	for rows.Next() {
		var a, b, c int
		var detail string
		if err := rows.Scan(&a, &b, &c, &detail); err != nil {
			t.Fatal(err)
		}
		plan += detail + "\n"
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan, "events_user_name (user_id=? AND name=? AND occurred_at>?)") {
		t.Fatal(plan)
	}
}
