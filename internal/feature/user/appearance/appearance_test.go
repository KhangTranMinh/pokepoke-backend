package appearance

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/server"
)

// plans is Plans with a plan per user.
type plans struct {
	mu sync.Mutex
	of map[string]string
}

func (p *plans) set(user, plan string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.of[user] = plan
}

func (p *plans) CurrentPlan(_ context.Context, user string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.of[user], nil
}

func (p *plans) CurrentPlanTx(ctx context.Context, _ *sql.Tx, user string) (string, error) {
	return p.CurrentPlan(ctx, user)
}

type tokenIsUser struct{}

func (tokenIsUser) Authenticate(_ context.Context, token string) (auth.Principal, error) {
	if token == "" {
		return auth.Principal{}, auth.ErrUnauthorized
	}
	return auth.Principal{UserID: token}, nil
}

type flagSet map[string]bool

func (f flagSet) Enabled(_ context.Context, key string, _ flags.Subject) bool { return f[key] }

type env struct {
	db      *db.DB
	plans   *plans
	flags   flagSet
	handler http.Handler
}

func newEnv(t *testing.T, users ...string) *env {
	t.Helper()
	d, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, id := range users {
		if err := d.CreateUser(t.Context(), db.NewUser{ID: id, Email: id + "@example.com", DisplayName: id, CreatedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.ApplyCatalog(t.Context(), []db.CatalogItem{{ID: 25, Name: "pikachu"}, {ID: 4, Name: "charmander"}}, 1); err != nil {
		t.Fatal(err)
	}
	if err := d.SetImageStatus(t.Context(), 25, "cached"); err != nil {
		t.Fatal(err)
	}
	e := &env{db: d, plans: &plans{of: map[string]string{}}, flags: flagSet{flags.Appearance: true}}
	log := slog.New(slog.DiscardHandler)
	svc := NewService(d, e.plans, "https://x.test/images/", clock.RealClock{})
	e.handler = server.NewHandler(log, d, NewHandler(svc, tokenIsUser{}, e.flags, log).Register)
	return e
}

func (e *env) do(t *testing.T, user, method, body string) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest(method, "/v1/me/appearance", strings.NewReader(body))
	if user != "" {
		r.Header.Set("Authorization", "Bearer "+user)
	}
	w := httptest.NewRecorder()
	e.handler.ServeHTTP(w, r)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(method, w.Code, w.Body.String())
	}
	if w.Code == 200 && w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("cache control", w.Header())
	}
	return w.Code, out
}

func body(avatar, frame, theme, icon string) string {
	return `{"avatarPokemonId":` + avatar + `,"frameId":` + frame + `,"themeId":` + theme + `,"iconId":` + icon + `}`
}

func (e *env) put(t *testing.T, user, b string) map[string]any {
	t.Helper()
	code, out := e.do(t, user, "PUT", b)
	if code != 200 {
		t.Fatal(b, code, out)
	}
	return out
}

func wantJSON(t *testing.T, got any, want string) {
	t.Helper()
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(w)
	if string(a) != string(b) {
		t.Fatalf("got  %s\nwant %s", a, b)
	}
}

const optionsJSON = `{
 "frames": [ { "id": "basic", "requiredPlan": "monthly" }, { "id": "gold", "requiredPlan": "yearly" } ],
 "themes": [
  { "id": "fire", "requiredPlan": "monthly" }, { "id": "water", "requiredPlan": "monthly" }, { "id": "grass", "requiredPlan": "monthly" },
  { "id": "electric", "requiredPlan": "yearly" }, { "id": "psychic", "requiredPlan": "yearly" }, { "id": "dragon", "requiredPlan": "yearly" }
 ],
 "icons": [
  { "id": "fire", "requiredPlan": "monthly" }, { "id": "water", "requiredPlan": "monthly" },
  { "id": "electric", "requiredPlan": "yearly" }, { "id": "dragon", "requiredPlan": "yearly" }
 ]
}`

const nothing = `{"avatarPokemonId":null,"frameId":null,"themeId":null,"iconId":null}`

// The sample of api.md §20.1.
func TestAppearance_TheContract(t *testing.T) {
	e := newEnv(t, "u1")
	code, out := e.do(t, "u1", "GET", "")
	if code != 200 {
		t.Fatal(code, out)
	}
	wantJSON(t, out, `{"selected":`+nothing+`,"effective":`+nothing+`,"avatarImageUrl":null,"options":`+optionsJSON+`}`)

	e.plans.set("u1", "monthly")
	chosen := body("25", `"basic"`, `"fire"`, "null")
	want := `{"selected":` + chosen + `,"effective":` + chosen + `,"avatarImageUrl":"https://x.test/images/thumb/25.png","options":` + optionsJSON + `}`
	wantJSON(t, e.put(t, "u1", chosen), want)
	_, out = e.do(t, "u1", "GET", "")
	wantJSON(t, out, want)

	// An image that is not there yet is the placeholder.
	out = e.put(t, "u1", body("4", `"basic"`, `"fire"`, "null"))
	if out["avatarImageUrl"] != "https://x.test/images/placeholder.png" {
		t.Fatal(out["avatarImageUrl"])
	}
}

func TestAppearance_EffectiveFollowsThePlan(t *testing.T) {
	e := newEnv(t, "u1")
	e.plans.set("u1", "yearly")
	chosen := body("25", `"gold"`, `"dragon"`, `"electric"`)
	e.put(t, "u1", chosen)
	free := `{"avatarPokemonId":25,"frameId":null,"themeId":null,"iconId":null}`
	for plan, want := range map[string]string{"": free, "monthly": free, "yearly": chosen} {
		e.plans.set("u1", plan)
		_, out := e.do(t, "u1", "GET", "")
		wantJSON(t, out["selected"], chosen)
		wantJSON(t, out["effective"], want)
	}
}

func TestAppearance_PlanRequired(t *testing.T) {
	e := newEnv(t, "u1")
	refused := func(b, plan string) {
		t.Helper()
		code, out := e.do(t, "u1", "PUT", b)
		d, _ := out["error"].(map[string]any)
		if code != 403 || d["code"] != "plan_required" || d["requiredPlan"] != plan {
			t.Fatal(b, code, out)
		}
	}
	refused(body("25", `"basic"`, "null", "null"), "monthly")
	refused(body("null", "null", `"fire"`, "null"), "monthly")
	refused(body("null", "null", "null", `"water"`), "monthly")
	refused(body("null", `"basic"`, `"psychic"`, "null"), "yearly") // the plan that allows all of it
	_, out := e.do(t, "u1", "GET", "")
	wantJSON(t, out["selected"], nothing) // nothing was stored, not even the avatar

	e.put(t, "u1", body("25", "null", "null", "null")) // the avatar is free

	e.plans.set("u1", "monthly")
	refused(body("25", `"gold"`, "null", "null"), "yearly")
	e.plans.set("u1", "yearly")
	e.put(t, "u1", body("25", `"gold"`, `"dragon"`, `"dragon"`))

	// The plan ends: what is kept is fine, also while another field changes.
	e.plans.set("u1", "")
	e.put(t, "u1", body("4", `"gold"`, `"dragon"`, `"dragon"`))
	e.put(t, "u1", body("4", "null", `"dragon"`, `"dragon"`)) // back to the default is free
	refused(body("4", "null", `"electric"`, `"dragon"`), "yearly")
	refused(body("4", `"gold"`, `"dragon"`, `"dragon"`), "yearly") // given up, so choosing it again needs the plan
	e.plans.set("u1", "monthly")
	refused(body("4", "null", `"electric"`, `"dragon"`), "yearly")
	e.put(t, "u1", body("4", `"basic"`, `"grass"`, `"dragon"`))
}

func TestAppearance_InvalidInput(t *testing.T) {
	e := newEnv(t, "u1")
	e.plans.set("u1", "yearly")
	for b, fields := range map[string]string{
		`{}`:   `["avatarPokemonId","frameId","themeId","iconId"]`,
		`null`: `["avatarPokemonId","frameId","themeId","iconId"]`,
		`{"avatarPokemonId":25,"frameId":null,"themeId":null}`: `["iconId"]`,
		body("0", "null", "null", "null"):                      `["avatarPokemonId"]`,
		body("-3", "null", "null", "null"):                     `["avatarPokemonId"]`,
		body("2.5", "null", "null", "null"):                    `["avatarPokemonId"]`,
		body(`"25"`, "null", "null", "null"):                   `["avatarPokemonId"]`,
		body("null", `"silver"`, `""`, `"grass"`):              `["frameId","themeId","iconId"]`,
		body("null", `7`, `"Fire"`, `{}`):                      `["frameId","themeId","iconId"]`,
	} {
		code, out := e.do(t, "u1", "PUT", b)
		d, _ := out["error"].(map[string]any)
		if code != 400 || d["code"] != "invalid_body" {
			t.Fatal(b, code, out)
		}
		wantJSON(t, d["fields"], fields)
	}
	for _, b := range []string{"", "[]", `"x"`, "{"} {
		if code, out := e.do(t, "u1", "PUT", b); code != 400 {
			t.Fatal(b, code, out)
		}
	}
	code, out := e.do(t, "u1", "PUT", body("999", "null", "null", "null"))
	if d, _ := out["error"].(map[string]any); code != 404 || d["code"] != "pokemon_not_found" {
		t.Fatal(code, out)
	}
}

// A Pokémon that left the list later stays the avatar of those who have it.
func TestAppearance_HiddenPokemon(t *testing.T) {
	e := newEnv(t, "u1", "u2")
	e.put(t, "u1", body("4", "null", "null", "null"))
	if err := e.db.ApplyCatalog(t.Context(), []db.CatalogItem{{ID: 25, Name: "pikachu"}}, 2); err != nil {
		t.Fatal(err)
	}
	e.put(t, "u1", body("4", "null", "null", "null"))
	if code, out := e.do(t, "u2", "PUT", body("4", "null", "null", "null")); code != 404 {
		t.Fatal(code, out)
	}
}

func TestAppearance_AccessAndFlag(t *testing.T) {
	e := newEnv(t, "u1", "u2")
	for _, method := range []string{"GET", "PUT"} {
		if code, _ := e.do(t, "", method, nothing); code != 401 {
			t.Fatal(method, code)
		}
	}
	// The flag only refuses changing (api.md §13.4).
	delete(e.flags, flags.Appearance)
	code, out := e.do(t, "u1", "PUT", nothing)
	if d, _ := out["error"].(map[string]any); code != 403 || d["code"] != "feature_disabled" || d["feature"] != "appearance" {
		t.Fatal(code, out)
	}
	if code, _ = e.do(t, "u1", "GET", ""); code != 200 {
		t.Fatal(code)
	}
	e.flags[flags.Appearance] = true

	e.put(t, "u1", body("25", "null", "null", "null"))
	if _, out = e.do(t, "u2", "GET", ""); out["avatarImageUrl"] != nil {
		t.Fatal("the choice of another account", out)
	}
	if _, err := e.db.DeleteUser(t.Context(), "u1"); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"GET", "PUT"} {
		if code, out := e.do(t, "u1", method, nothing); code != 401 {
			t.Fatal(method, code, out)
		}
	}
	var n int
	if err := e.db.Read.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM user_appearance").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}

func TestAppearance_ParallelPuts(t *testing.T) {
	e := newEnv(t, "u1")
	e.plans.set("u1", "yearly")
	choices := []string{body("25", `"gold"`, `"dragon"`, `"fire"`), body("4", `"basic"`, `"water"`, `"dragon"`)}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest(http.MethodPut, "/v1/me/appearance", strings.NewReader(choices[i%2]))
			r.Header.Set("Authorization", "Bearer u1")
			w := httptest.NewRecorder()
			e.handler.ServeHTTP(w, r)
			if w.Code != 200 {
				t.Error(w.Code, w.Body.String())
			}
		}()
	}
	wg.Wait()
	_, out := e.do(t, "u1", "GET", "")
	got, _ := json.Marshal(out["selected"])
	if s := string(got); !strings.Contains(s, `"gold"`) == !strings.Contains(s, `"basic"`) || strings.Contains(s, `"gold"`) != strings.Contains(s, `:25`) {
		t.Fatal("a mix of two choices", s)
	}
}

// The plan comparison of GET /v1/payments/products must count what can really be chosen.
func TestCatalog_AgreesWithTheBenefitsTable(t *testing.T) {
	options := map[string][]Option{"avatar_frames": catalog.Frames, "themes": catalog.Themes, "app_icons": catalog.Icons}
	seen := 0
	for _, b := range payment.StoreCatalog(true, true).Benefits {
		list, ok := options[b.Key]
		if !ok {
			continue
		}
		seen++
		for plan, value := range map[string]int{"": b.Values.Free, payment.PlanMonthly: b.Values.Monthly, payment.PlanYearly: b.Values.Yearly} {
			unlocked := 0
			for _, o := range list {
				if rank(o.RequiredPlan) == 0 {
					t.Fatal(b.Key, o, "unknown or free plan")
				}
				if rank(plan) >= rank(o.RequiredPlan) {
					unlocked++
				}
			}
			switch {
			case value == -1 && unlocked != len(list), value != -1 && unlocked != value:
				t.Error(b.Key, plan, "table says", value, "catalog unlocks", unlocked)
			}
		}
	}
	if seen != len(options) {
		t.Fatal("benefit lines", seen)
	}
}

type brokenPlans struct{}

func (brokenPlans) CurrentPlan(context.Context, string) (string, error) {
	return "", errors.New("boom")
}
func (brokenPlans) CurrentPlanTx(context.Context, *sql.Tx, string) (string, error) {
	return "", errors.New("boom")
}

func TestAppearance_FailuresAre500AndStoreNothing(t *testing.T) {
	e := newEnv(t, "u1")
	log := slog.New(slog.DiscardHandler)
	svc := NewService(e.db, brokenPlans{}, "https://x.test/images", clock.RealClock{})
	e.handler = server.NewHandler(log, e.db, NewHandler(svc, tokenIsUser{}, e.flags, log).Register)
	for _, method := range []string{"GET", "PUT"} {
		if code, out := e.do(t, "u1", method, body("25", "null", "null", "null")); code != 500 {
			t.Fatal(method, code, out)
		}
	}
	if a, err := e.db.Appearance(t.Context(), "u1"); err != nil || a != (db.Appearance{}) {
		t.Fatal(a, err)
	}
}
