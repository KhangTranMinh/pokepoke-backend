package quizzes_test

import (
	"database/sql"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/fakes"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/seed"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

const quizListRows = 50 // the rows of one screen of the list

func TestQuizzes_OneQuizIsSuggestedCreatedOffOnceAndPreviewed(t *testing.T) {
	e := server.NewEnv(t)
	seed.Catalog(t, e)
	c := e.Login(t)
	server.MustContain(t, e.Get(t, c, "/admin/operations/quizzes"), `href="/admin/operations/quizzes" class="active"`, "12 Pokémon have artwork", "No quizzes.", `<option value="bulbasaur">`)
	if rec := e.Do(http.MethodGet, "/admin/operations/quizzes/new?pokemon=agumon", nil, server.Cookie(c)); rec.Code != http.StatusNotFound {
		t.Errorf("unknown pokemon: %d", rec.Code)
	}
	body := e.Get(t, c, "/admin/operations/quizzes/new?pokemon=4")
	server.MustContain(t, body, "New quiz: charmander (#4)", server.BaseURL+"/images/thumb/4.png")
	suggested := server.WrongInput.FindAllStringSubmatch(body, -1)
	if len(suggested) != 3 {
		t.Fatalf("suggestions: %v", suggested)
	}
	names := []string{"charmander", suggested[0][1], suggested[1][1], suggested[2][1]}
	slices.Sort(names)
	if len(slices.Compact(slices.Clone(names))) != 4 {
		t.Fatalf("names repeat: %v", names)
	}

	token := e.CSRF(t, c)
	form := url.Values{"csrf": {token}, "pokemon": {"charmander"}, "wrong1": {"Squirtle"}, "wrong2": {"charmeleon"}, "wrong3": {"squirtle"}}
	code, body, _ := e.Post(c, "/admin/operations/quizzes", form)
	if code != http.StatusBadRequest || !strings.Contains(body, "must all be different") {
		t.Fatalf("repeated name: %d", code)
	}
	form.Set("wrong3", "agumon")
	if code, body, _ = e.Post(c, "/admin/operations/quizzes", form); code != http.StatusBadRequest || !strings.Contains(body, "not a Pokémon in the list") {
		t.Fatalf("unknown name: %d", code)
	}
	form.Set("wrong3", "metapod")
	form.Set("nonce", e.Nonce(t, c, "/admin/operations/quizzes", form))
	if len(e.QuizList(t)) != 0 {
		t.Fatal("review created a quiz")
	}
	for i, done := range []string{"created", "duplicate"} {
		code, _, loc := e.Post(c, "/admin/operations/quizzes/apply", form)
		if code != http.StatusSeeOther || loc != "/admin/operations/quizzes?done="+done+"&id=1" {
			t.Fatalf("apply %d: %d %q", i, code, loc)
		}
	}
	list := e.QuizList(t)
	if len(list) != 1 || list[0].State() != db.QuizNew || list[0].PokemonName != "charmander" {
		t.Fatalf("quizzes: %+v", list)
	}
	options, err := e.DB.QuizOptions(t.Context(), 1)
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
	rec := e.Do(http.MethodGet, "/admin/operations/quizzes?id=1", nil, server.Cookie(c))
	server.MustContain(t, rec.Body.String(), "waiting for review", "charmander (right)", "metapod", server.BaseURL+"/images/quiz/"+list[0].Silhouette, server.BaseURL+"/images/thumb/4.png", "Answered by 0; correct: -.")
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "img-src 'self' "+server.BaseURL) {
		t.Errorf("CSP %q does not allow the images", csp)
	}
	for _, path := range []string{"/admin/operations/quizzes?id=99", "/admin/operations/quizzes?id=x"} {
		if rec := e.Do(http.MethodGet, path, nil, server.Cookie(c)); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
}

func TestQuizzes_ArtworkThatCannotBeDrawnCreatesNothing(t *testing.T) {
	e := server.NewEnv(t)
	seed.Catalog(t, e)
	if err := e.Images.Save(1, fakes.Artwork(t, false), fakes.Artwork(t, false)); err != nil {
		t.Fatal(err)
	}
	c := e.Login(t)
	form := url.Values{"csrf": {e.CSRF(t, c)}, "pokemon": {"bulbasaur"}, "wrong1": {"ivysaur"}, "wrong2": {"venusaur"}, "wrong3": {"metapod"}}
	form.Set("nonce", e.Nonce(t, c, "/admin/operations/quizzes", form))
	for range 2 { // a failed run is forgotten, not remembered as done
		code, body, _ := e.Post(c, "/admin/operations/quizzes/apply", form)
		if code != http.StatusBadRequest || !strings.Contains(body, "no transparent background") {
			t.Fatalf("apply: %d %s", code, body)
		}
	}
	if len(e.QuizList(t)) != 0 {
		t.Error("a quiz was stored")
	}
}

func TestQuizzes_BulkCreatesOffInRandomOrderOnceAndReportsFailures(t *testing.T) {
	e := server.NewEnv(t)
	seed.Catalog(t, e)
	if err := e.Images.Save(2, fakes.Artwork(t, false), fakes.Artwork(t, false)); err != nil {
		t.Fatal(err)
	}
	c := e.Login(t)
	token := e.CSRF(t, c)
	form := url.Values{"csrf": {token}, "count": {"50"}, "list": {""}}
	code, body, _ := e.Post(c, "/admin/operations/quizzes/bulk", form)
	if code != http.StatusOK || !strings.Contains(body, "Create 12 quizzes") || !strings.Contains(body, "picked at random") {
		t.Fatalf("review: %d %s", code, body)
	}
	form.Set("count", "12")
	form.Set("nonce", server.NonceField.FindStringSubmatch(body)[1])
	code, _, loc := e.Post(c, "/admin/operations/quizzes/bulk/apply", form)
	if code != http.StatusSeeOther || !strings.HasPrefix(loc, "/admin/operations/quizzes?batch=") {
		t.Fatalf("apply: %d %q", code, loc)
	}
	server.MustContain(t, e.Get(t, c, loc), "Created 11 quizzes, skipped 1", "ivysaur: artwork has no transparent background", "waiting for review")

	code, _, again := e.Post(c, "/admin/operations/quizzes/bulk/apply", form)
	if code != http.StatusSeeOther || !strings.Contains(again, "done=duplicate") {
		t.Fatalf("second apply: %d %q", code, again)
	}
	server.MustContain(t, e.Get(t, c, again), "nothing was created a second time", "Created 11 quizzes")
	list := e.QuizList(t)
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
	server.MustContain(t, e.Get(t, c, "/admin/operations/quizzes"), "1 Pokémon have artwork")
}

func TestQuizzes_BulkByNameSkipsTakenOnesAndRejectsBadForms(t *testing.T) {
	e := server.NewEnv(t)
	seed.Catalog(t, e)
	c := e.Login(t)
	token := e.CSRF(t, c)
	apply := func(list string) string {
		form := url.Values{"csrf": {token}, "count": {""}, "list": {list}}
		form.Set("nonce", e.Nonce(t, c, "/admin/operations/quizzes/bulk", form))
		code, _, loc := e.Post(c, "/admin/operations/quizzes/bulk/apply", form)
		if code != http.StatusSeeOther {
			t.Fatalf("apply %q: %d", list, code)
		}
		return e.Get(t, c, loc)
	}
	server.MustContain(t, apply("charizard, 7\ncharizard"), "Created 2 quizzes, skipped 0")
	server.MustContain(t, apply("charizard;metapod"), "Created 1 quizzes, skipped 1", "charizard: already has a quiz")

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
		if code, _, _ := e.Post(c, "/admin/operations/quizzes/bulk", bad); code != http.StatusBadRequest {
			t.Errorf("%v: %d", bad, code)
		}
	}
	form := url.Values{"csrf": {token}, "count": {"1"}, "nonce": {"short"}}
	if code, _, _ := e.Post(c, "/admin/operations/quizzes/bulk/apply", form); code != http.StatusBadRequest {
		t.Errorf("bad nonce: %d", code)
	}
}

func TestQuizzes_SwitchSeveralInTwoStepsAndShowTheRate(t *testing.T) {
	e := server.NewEnv(t)
	seed.Catalog(t, e)
	seed.Ash(t, e)
	c := e.Login(t)
	token := e.CSRF(t, c)
	for _, id := range []int64{1, 4, 7} {
		if _, err := e.Cfg.Quizzes.Create(t.Context(), id, []string{"metapod", "butterfree", "caterpie"}, false); err != nil {
			t.Fatal(err)
		}
	}
	e.Clk.Advance(time.Minute)
	states := func() string {
		var s []string
		for _, q := range slices.Backward(e.QuizList(t)) {
			s = append(s, q.State())
		}
		return strings.Join(s, " ")
	}
	form := url.Values{"csrf": {token}, "to": {"on"}, "id": {"1", "2"}}
	code, body, _ := e.Post(c, "/admin/operations/quizzes/switch", form)
	if code != http.StatusOK || states() != "new new new" {
		t.Fatalf("review: %d, %s", code, states())
	}
	server.MustContain(t, body, "Switch 2 quizzes on", "#1 bulbasaur", "#2 charmander", `action="/admin/operations/quizzes/switch/apply"`)
	code, _, loc := e.Post(c, "/admin/operations/quizzes/switch/apply", form)
	if code != http.StatusSeeOther || loc != "/admin/operations/quizzes?done=saved" || states() != "on on new" {
		t.Fatalf("apply: %d %q %s", code, loc, states())
	}
	// Switching a draft off rejects it.
	code, _, loc = e.Post(c, "/admin/operations/quizzes/switch/apply", url.Values{"csrf": {token}, "to": {"off"}, "id": {"3"}})
	if code != http.StatusSeeOther || loc != "/admin/operations/quizzes?id=3&done=saved" || states() != "on on off" {
		t.Fatalf("off: %d %q %s", code, loc, states())
	}
	options, err := e.DB.QuizOptions(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.DB.InTx(t.Context(), func(tx *sql.Tx) error {
		return db.InsertQuizAnswerTx(t.Context(), tx, seed.FlagUser, 1, db.QuizAnswer{Tried: []int64{options[0].ID}, Attempts: 1, Result: "correct", Day: "2026-12-15"}, 1)
	}); err != nil {
		t.Fatal(err)
	}
	server.MustContain(t, e.Get(t, c, "/admin/operations/quizzes?state=on"), "100 % (1 of 1)", "bulbasaur (right)")
	if body := e.Get(t, c, "/admin/operations/quizzes?state=off"); strings.Contains(body, "bulbasaur (right)") || !strings.Contains(body, "squirtle (right)") {
		t.Error("state filter")
	}
	server.MustContain(t, e.Get(t, c, "/admin/operations/quizzes?check=all"), `value="1" checked`)

	for name, bad := range map[string]url.Values{
		"no action": {"id": {"1"}}, "unknown id": {"to": {"on"}, "id": {"99"}}, "bad id": {"to": {"on"}, "id": {"x"}}, "nothing ticked": {"to": {"on"}},
	} {
		bad.Set("csrf", token)
		if code, _, _ := e.Post(c, "/admin/operations/quizzes/switch/apply", bad); code < 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
}

func TestQuizzes_ListPagesByQuizID(t *testing.T) {
	e := server.NewEnv(t)
	seed.Catalog(t, e)
	c := e.Login(t)
	for range quizListRows + 1 {
		if _, err := e.Cfg.Quizzes.Create(t.Context(), 1, []string{"metapod", "butterfree", "caterpie"}, false); err != nil {
			t.Fatal(err)
		}
	}
	server.MustContain(t, e.Get(t, c, "/admin/operations/quizzes?state=new"), `href="/admin/operations/quizzes?before=2&amp;state=new"`)
	server.MustContain(t, e.Get(t, c, "/admin/operations/quizzes?before=2&state=new"), ">#1</a>", `href="/admin/operations/quizzes?state=new"`,
		`href="/admin/operations/quizzes?before=2&amp;check=all&amp;state=new"`) // ticking all stays on this page
}

func TestQuizzes_EveryWriteNeedsASessionAndTheCSRFToken(t *testing.T) {
	e := server.NewEnv(t)
	seed.Catalog(t, e)
	c := e.Login(t)
	for _, path := range []string{"", "/apply", "/bulk", "/bulk/apply", "/switch", "/switch/apply"} {
		form := url.Values{"csrf": {"nope"}, "count": {"5"}, "to": {"on"}, "id": {"1"}, "nonce": {strings.Repeat("a", 32)}}
		if code, _, _ := e.Post(c, "/admin/operations/quizzes"+path, form); code != http.StatusForbidden {
			t.Errorf("%q without token: %d", path, code)
		}
		if rec := e.Do(http.MethodPost, "/admin/operations/quizzes"+path, form); rec.Code != http.StatusSeeOther {
			t.Errorf("%q without session: %d", path, rec.Code)
		}
	}
	if len(e.QuizList(t)) != 0 {
		t.Error("a quiz was created")
	}
}
