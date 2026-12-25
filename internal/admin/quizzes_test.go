package admin

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/images"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

var quizPokemon = []string{
	"bulbasaur", "ivysaur", "venusaur", "charmander", "charmeleon", "charizard",
	"squirtle", "wartortle", "blastoise", "caterpie", "metapod", "butterfree",
}

func testArtwork(t *testing.T, transparent bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			if !transparent || (x > 3 && x < 12 && y > 3 && y < 12) {
				img.SetNRGBA(x, y, color.NRGBA{R: 200, G: 100, A: 255})
			}
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// addCatalog fills the catalog with quizPokemon (id = index + 1), artwork cached.
func (e *env) addCatalog(t *testing.T) {
	t.Helper()
	items := make([]db.CatalogItem, len(quizPokemon))
	for i, n := range quizPokemon {
		items[i] = db.CatalogItem{ID: int64(i + 1), Name: n}
	}
	if err := e.db.ApplyCatalog(t.Context(), items, 1); err != nil {
		t.Fatal(err)
	}
	if err := e.images.EnsurePlaceholder(); err != nil {
		t.Fatal(err)
	}
	art := testArtwork(t, true)
	for i := range quizPokemon {
		id := int64(i + 1)
		if err := e.images.Save(id, art, art); err != nil {
			t.Fatal(err)
		}
		if err := e.db.SetImageStatus(t.Context(), id, images.StatusCached); err != nil {
			t.Fatal(err)
		}
	}
}

func (e *env) quizList(t *testing.T) []db.QuizStats {
	t.Helper()
	list, err := e.db.QuizzesWithStats(t.Context(), 0, "", 200)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func (e *env) post(c *http.Cookie, path string, form url.Values) (int, string, string) {
	rec := e.do(http.MethodPost, path, form, cookie(c))
	return rec.Code, rec.Body.String(), rec.Header().Get("Location")
}

func (e *env) nonce(t *testing.T, c *http.Cookie, path string, form url.Values) string {
	t.Helper()
	code, body, _ := e.post(c, path, form)
	m := nonceField.FindStringSubmatch(body)
	if code != http.StatusOK || m == nil {
		t.Fatalf("review %s: %d %s", path, code, body)
	}
	return m[1]
}

var wrongInput = regexp.MustCompile(`name="wrong[123]" value="([a-z-]+)"`)

func TestQuizzes_OneQuizIsSuggestedCreatedOffOnceAndPreviewed(t *testing.T) {
	e := newEnv(t)
	e.addCatalog(t)
	c := e.login(t)
	mustContain(t, e.get(t, c, "/admin/quizzes"), `href="/admin/quizzes" class="active"`, "12 Pokémon have artwork", "No quizzes.", `<option value="bulbasaur">`)
	if rec := e.do(http.MethodGet, "/admin/quizzes/new?pokemon=agumon", nil, cookie(c)); rec.Code != http.StatusNotFound {
		t.Errorf("unknown pokemon: %d", rec.Code)
	}
	body := e.get(t, c, "/admin/quizzes/new?pokemon=4")
	mustContain(t, body, "New quiz: charmander (#4)", baseURL+"/images/thumb/4.png")
	suggested := wrongInput.FindAllStringSubmatch(body, -1)
	if len(suggested) != 3 {
		t.Fatalf("suggestions: %v", suggested)
	}
	names := []string{"charmander", suggested[0][1], suggested[1][1], suggested[2][1]}
	slices.Sort(names)
	if len(slices.Compact(slices.Clone(names))) != 4 {
		t.Fatalf("names repeat: %v", names)
	}

	token := e.csrf(t, c)
	form := url.Values{"csrf": {token}, "pokemon": {"charmander"}, "wrong1": {"Squirtle"}, "wrong2": {"charmeleon"}, "wrong3": {"squirtle"}}
	code, body, _ := e.post(c, "/admin/quizzes", form)
	if code != http.StatusBadRequest || !strings.Contains(body, "must all be different") {
		t.Fatalf("repeated name: %d", code)
	}
	form.Set("wrong3", "agumon")
	if code, body, _ = e.post(c, "/admin/quizzes", form); code != http.StatusBadRequest || !strings.Contains(body, "not a Pokémon in the list") {
		t.Fatalf("unknown name: %d", code)
	}
	form.Set("wrong3", "metapod")
	form.Set("nonce", e.nonce(t, c, "/admin/quizzes", form))
	if len(e.quizList(t)) != 0 {
		t.Fatal("review created a quiz")
	}
	for i, done := range []string{"created", "duplicate"} {
		code, _, loc := e.post(c, "/admin/quizzes/apply", form)
		if code != http.StatusSeeOther || loc != "/admin/quizzes?done="+done+"&id=1" {
			t.Fatalf("apply %d: %d %q", i, code, loc)
		}
	}
	list := e.quizList(t)
	if len(list) != 1 || list[0].State() != db.QuizNew || list[0].PokemonName != "charmander" {
		t.Fatalf("quizzes: %+v", list)
	}
	options, err := e.db.QuizOptions(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	right := 0
	for _, o := range options {
		if o.Correct {
			right++
		}
	}
	if len(options) != 4 || right != 1 {
		t.Fatalf("options: %+v", options)
	}
	rec := e.do(http.MethodGet, "/admin/quizzes?id=1", nil, cookie(c))
	mustContain(t, rec.Body.String(), "waiting for review", "charmander (right)", "metapod", baseURL+"/images/quiz/"+list[0].Silhouette, baseURL+"/images/thumb/4.png", "Answered by 0; correct: -.")
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "img-src 'self' "+baseURL) {
		t.Errorf("CSP %q does not allow the images", csp)
	}
	for _, path := range []string{"/admin/quizzes?id=99", "/admin/quizzes?id=x"} {
		if rec := e.do(http.MethodGet, path, nil, cookie(c)); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
}

func TestQuizzes_ArtworkThatCannotBeDrawnCreatesNothing(t *testing.T) {
	e := newEnv(t)
	e.addCatalog(t)
	if err := e.images.Save(1, testArtwork(t, false), testArtwork(t, false)); err != nil {
		t.Fatal(err)
	}
	c := e.login(t)
	form := url.Values{"csrf": {e.csrf(t, c)}, "pokemon": {"bulbasaur"}, "wrong1": {"ivysaur"}, "wrong2": {"venusaur"}, "wrong3": {"metapod"}}
	form.Set("nonce", e.nonce(t, c, "/admin/quizzes", form))
	for range 2 { // a failed run is forgotten, not remembered as done
		code, body, _ := e.post(c, "/admin/quizzes/apply", form)
		if code != http.StatusBadRequest || !strings.Contains(body, "no transparent background") {
			t.Fatalf("apply: %d %s", code, body)
		}
	}
	if len(e.quizList(t)) != 0 {
		t.Error("a quiz was stored")
	}
}

func TestQuizzes_BulkCreatesOffInRandomOrderOnceAndReportsFailures(t *testing.T) {
	e := newEnv(t)
	e.addCatalog(t)
	if err := e.images.Save(2, testArtwork(t, false), testArtwork(t, false)); err != nil {
		t.Fatal(err)
	}
	c := e.login(t)
	token := e.csrf(t, c)
	form := url.Values{"csrf": {token}, "count": {"50"}, "list": {""}}
	code, body, _ := e.post(c, "/admin/quizzes/bulk", form)
	if code != http.StatusOK || !strings.Contains(body, "Create 12 quizzes") || !strings.Contains(body, "picked at random") {
		t.Fatalf("review: %d %s", code, body)
	}
	form.Set("count", "12")
	form.Set("nonce", nonceField.FindStringSubmatch(body)[1])
	code, _, loc := e.post(c, "/admin/quizzes/bulk/apply", form)
	if code != http.StatusSeeOther || !strings.HasPrefix(loc, "/admin/quizzes?batch=") {
		t.Fatalf("apply: %d %q", code, loc)
	}
	mustContain(t, e.get(t, c, loc), "Created 11 quizzes, skipped 1", "ivysaur: artwork has no transparent background", "waiting for review")

	code, _, again := e.post(c, "/admin/quizzes/bulk/apply", form)
	if code != http.StatusSeeOther || !strings.Contains(again, "done=duplicate") {
		t.Fatalf("second apply: %d %q", code, again)
	}
	mustContain(t, e.get(t, c, again), "nothing was created a second time", "Created 11 quizzes")
	list := e.quizList(t)
	if len(list) != 11 {
		t.Fatalf("%d quizzes", len(list))
	}
	var ids []int64 // Pokémon ids by ascending quiz id
	for _, q := range slices.Backward(list) {
		if q.State() != db.QuizNew {
			t.Errorf("quiz %d is %s", q.ID, q.State())
		}
		ids = append(ids, q.PokemonID)
	}
	if slices.IsSorted(ids) {
		t.Errorf("quiz ids follow the Pokédex: %v", ids)
	}

	// Only the Pokémon that failed is left to pick.
	mustContain(t, e.get(t, c, "/admin/quizzes"), "1 Pokémon have artwork")
}

func TestQuizzes_BulkByNameSkipsTakenOnesAndRejectsBadForms(t *testing.T) {
	e := newEnv(t)
	e.addCatalog(t)
	c := e.login(t)
	token := e.csrf(t, c)
	apply := func(list string) string {
		form := url.Values{"csrf": {token}, "count": {""}, "list": {list}}
		form.Set("nonce", e.nonce(t, c, "/admin/quizzes/bulk", form))
		code, _, loc := e.post(c, "/admin/quizzes/bulk/apply", form)
		if code != http.StatusSeeOther {
			t.Fatalf("apply %q: %d", list, code)
		}
		return e.get(t, c, loc)
	}
	mustContain(t, apply("charizard, 7\ncharizard"), "Created 2 quizzes, skipped 0")
	mustContain(t, apply("charizard;metapod"), "Created 1 quizzes, skipped 1", "charizard: already has a quiz")

	for _, bad := range []url.Values{
		{"count": {"0"}}, {"count": {"51"}}, {"count": {"x"}}, {"list": {"agumon"}},
		{"list": {strings.Repeat("1 ", 2) + func() string {
			var s []string
			for i := range 51 {
				s = append(s, strconv.Itoa(i+1))
			}
			return strings.Join(s, " ")
		}()}},
	} {
		bad.Set("csrf", token)
		if code, _, _ := e.post(c, "/admin/quizzes/bulk", bad); code != http.StatusBadRequest {
			t.Errorf("%v: %d", bad, code)
		}
	}
	form := url.Values{"csrf": {token}, "count": {"1"}, "nonce": {"short"}}
	if code, _, _ := e.post(c, "/admin/quizzes/bulk/apply", form); code != http.StatusBadRequest {
		t.Errorf("bad nonce: %d", code)
	}
}

func TestQuizzes_SwitchSeveralInTwoStepsAndShowTheRate(t *testing.T) {
	e := newEnv(t)
	e.addCatalog(t)
	e.addAsh(t)
	c := e.login(t)
	token := e.csrf(t, c)
	for _, id := range []int64{1, 4, 7} {
		if _, err := e.dash.cfg.Quizzes.Create(t.Context(), id, []string{"metapod", "butterfree", "caterpie"}, false); err != nil {
			t.Fatal(err)
		}
	}
	e.clk.Advance(time.Minute)
	states := func() string {
		var s []string
		for _, q := range slices.Backward(e.quizList(t)) {
			s = append(s, q.State())
		}
		return strings.Join(s, " ")
	}
	form := url.Values{"csrf": {token}, "to": {"on"}, "id": {"1", "2"}}
	code, body, _ := e.post(c, "/admin/quizzes/switch", form)
	if code != http.StatusOK || states() != "new new new" {
		t.Fatalf("review: %d, %s", code, states())
	}
	mustContain(t, body, "Switch 2 quizzes on", "#1 bulbasaur", "#2 charmander", `action="/admin/quizzes/switch/apply"`)
	code, _, loc := e.post(c, "/admin/quizzes/switch/apply", form)
	if code != http.StatusSeeOther || loc != "/admin/quizzes?done=saved" || states() != "on on new" {
		t.Fatalf("apply: %d %q %s", code, loc, states())
	}
	// Switching a draft off rejects it.
	code, _, loc = e.post(c, "/admin/quizzes/switch/apply", url.Values{"csrf": {token}, "to": {"off"}, "id": {"3"}})
	if code != http.StatusSeeOther || loc != "/admin/quizzes?id=3&done=saved" || states() != "on on off" {
		t.Fatalf("off: %d %q %s", code, loc, states())
	}
	options, err := e.db.QuizOptions(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.db.InTx(t.Context(), func(tx *sql.Tx) error {
		return db.InsertQuizAnswerTx(t.Context(), tx, flagUser, 1, db.QuizAnswer{Tried: []int64{options[0].ID}, Attempts: 1, Result: "correct", Day: "2026-12-15"}, 1)
	}); err != nil {
		t.Fatal(err)
	}
	mustContain(t, e.get(t, c, "/admin/quizzes?state=on"), "100 % (1 of 1)", "bulbasaur (right)")
	if body := e.get(t, c, "/admin/quizzes?state=off"); strings.Contains(body, "bulbasaur (right)") || !strings.Contains(body, "squirtle (right)") {
		t.Error("state filter")
	}
	mustContain(t, e.get(t, c, "/admin/quizzes?check=all"), `value="1" checked`)

	for name, bad := range map[string]url.Values{
		"no action": {"id": {"1"}}, "unknown id": {"to": {"on"}, "id": {"99"}}, "bad id": {"to": {"on"}, "id": {"x"}}, "nothing ticked": {"to": {"on"}},
	} {
		bad.Set("csrf", token)
		if code, _, _ := e.post(c, "/admin/quizzes/switch/apply", bad); code < 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
}

func TestQuizzes_ListPagesByQuizID(t *testing.T) {
	e := newEnv(t)
	e.addCatalog(t)
	c := e.login(t)
	for range quizListRows + 1 {
		if _, err := e.dash.cfg.Quizzes.Create(t.Context(), 1, []string{"metapod", "butterfree", "caterpie"}, false); err != nil {
			t.Fatal(err)
		}
	}
	mustContain(t, e.get(t, c, "/admin/quizzes?state=new"), `href="/admin/quizzes?before=2&amp;state=new"`)
	mustContain(t, e.get(t, c, "/admin/quizzes?before=2&state=new"), ">#1</a>", `href="/admin/quizzes?state=new"`,
		`href="/admin/quizzes?before=2&amp;check=all&amp;state=new"`) // ticking all stays on this page
}

func TestQuizzes_EveryWriteNeedsASessionAndTheCSRFToken(t *testing.T) {
	e := newEnv(t)
	e.addCatalog(t)
	c := e.login(t)
	for _, path := range []string{"", "/apply", "/bulk", "/bulk/apply", "/switch", "/switch/apply"} {
		form := url.Values{"csrf": {"nope"}, "count": {"5"}, "to": {"on"}, "id": {"1"}, "nonce": {strings.Repeat("a", 32)}}
		if code, _, _ := e.post(c, "/admin/quizzes"+path, form); code != http.StatusForbidden {
			t.Errorf("%q without token: %d", path, code)
		}
		if rec := e.do(http.MethodPost, "/admin/quizzes"+path, form); rec.Code != http.StatusSeeOther {
			t.Errorf("%q without session: %d", path, rec.Code)
		}
	}
	if len(e.quizList(t)) != 0 {
		t.Error("a quiz was created")
	}
}

func TestOnceRuns_ARepeatWaitsForTheFirstRun(t *testing.T) {
	var o onceRuns
	release, entered := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _, _ = o.do(context.Background(), "k", func() (any, error) { close(entered); <-release; return 7, nil })
	}()
	<-entered
	if _, ok := o.result("k"); ok || !o.started("k") {
		t.Error("a running run has no result yet")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := o.do(cancelled, "k", nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled wait: %v", err)
	}
	close(release)
	res, first, err := o.do(context.Background(), "k", nil)
	wg.Wait()
	if res != 7 || first || err != nil {
		t.Errorf("repeat: %v %v %v", res, first, err)
	}
}
