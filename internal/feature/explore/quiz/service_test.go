package quiz

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/images"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

// testNow is 15:00 on 28 December in Vietnam.
var testNow = time.Date(2026, 12, 28, 8, 0, 0, 0, time.UTC)

// plan is an Entitlements giving a fixed number of retries.
type plan struct {
	retries int
	err     error
}

func (p *plan) QuizRetries(context.Context, string) (int, error) { return p.retries, p.err }

func (p *plan) QuizRetriesTx(context.Context, *sql.Tx, string) (int, error) { return p.retries, p.err }

type testEnv struct {
	db     *db.DB
	svc    *Service
	clk    *testClock
	plan   *plan
	events *events.Service
	files  images.Store
}

// pokemonNames are the catalog of the tests; the id of a name is its index + 1.
var pokemonNames = []string{"bulbasaur", "ivysaur", "venusaur", "charmander", "charmeleon", "charizard"}

func newEnv(t *testing.T, users ...string) *testEnv {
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
	files := images.Store{Dir: t.TempDir()}
	if err := files.EnsurePlaceholder(); err != nil {
		t.Fatal(err)
	}
	items := make([]db.CatalogItem, len(pokemonNames))
	for i, n := range pokemonNames {
		items[i] = db.CatalogItem{ID: int64(i + 1), Name: n}
	}
	if err := d.ApplyCatalog(t.Context(), items, 1); err != nil {
		t.Fatal(err)
	}
	art := artwork(t)
	for i := range pokemonNames {
		id := int64(i + 1)
		if err := files.Save(id, art, art); err != nil {
			t.Fatal(err)
		}
		if err := d.SetImageStatus(t.Context(), id, images.StatusCached); err != nil {
			t.Fatal(err)
		}
	}
	e := &testEnv{db: d, clk: &testClock{t: testNow}, plan: &plan{}, files: files}
	log := slog.New(slog.DiscardHandler)
	e.events = events.NewService(d, e.clk)
	e.svc = NewService(d, credit.NewService(d, 20, e.clk, log), e.events, e.plan, files,
		Config{DailyLimit: 10, Credit: 10, RetryCredit: 5, ImageBaseURL: "https://x.test/images/"}, e.clk, log)
	return e
}

// artwork is a generated 16 x 16 PNG: a coloured square on a transparent background.
func artwork(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := 4; y < 12; y++ {
		for x := 4; x < 12; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 200, G: 100, B: uint8(x * 10), A: 255})
		}
	}
	return encodePNG(t, img)
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// quiz creates an enabled quiz about pokemonID and returns its id, the right
// option and the three wrong ones.
func (e *testEnv) quiz(t *testing.T, pokemonID int64) (id, right int64, wrong []int64) {
	t.Helper()
	var names []string
	for i, n := range pokemonNames {
		if int64(i+1) != pokemonID && len(names) < WrongNames {
			names = append(names, n)
		}
	}
	id, err := e.svc.Create(t.Context(), pokemonID, names, true)
	if err != nil {
		t.Fatal(err)
	}
	_, options, err := e.svc.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range options {
		if o.Correct {
			right = o.ID
		} else {
			wrong = append(wrong, o.ID)
		}
	}
	return id, right, wrong
}

func (e *testEnv) count(t *testing.T, query string, args ...any) (n int) {
	t.Helper()
	if err := e.db.Read.QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *testEnv) balance(t *testing.T, user string) int64 {
	t.Helper()
	a, _, err := e.db.CreditAccount(t.Context(), user)
	if err != nil {
		t.Fatal(err)
	}
	return a.Balance
}

func (e *testEnv) answer(t *testing.T, user string, quizID, optionID int64) Outcome {
	t.Helper()
	out, err := e.svc.Answer(t.Context(), user, quizID, optionID)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAnswer_CorrectPaysOnce(t *testing.T) {
	e := newEnv(t, "u1")
	id, right, _ := e.quiz(t, 4)
	for i := range 3 { // resends read the same result
		out := e.answer(t, "u1", id, right)
		if out.Result != ResultCorrect || out.CreditEarned != 10 || out.CreditBalance != 30 || out.AttemptsLeft != 0 ||
			out.CorrectOptionID == nil || *out.CorrectOptionID != right || out.Pokemon.ID != 4 || out.Pokemon.Name != "charmander" || out.Daily.Used != 1 {
			t.Fatalf("answer %d: %+v", i, out)
		}
	}
	if e.balance(t, "u1") != 30 || e.count(t, "SELECT COUNT(*) FROM events WHERE name = 'quiz_answered'") != 1 {
		t.Fatal("paid or recorded twice")
	}
	if n := e.count(t, "SELECT COUNT(*) FROM events WHERE properties = '{\"credit\":10,\"result\":\"correct\"}' AND user_id = 'u1'"); n != 1 {
		t.Fatal("event properties")
	}
}

func TestAnswer_AnotherChoiceAfterTheEndIsRefused(t *testing.T) {
	e := newEnv(t, "u1")
	id, right, wrong := e.quiz(t, 1)
	out := e.answer(t, "u1", id, wrong[0])
	if out.Result != ResultWrong || out.AttemptsLeft != 0 || out.CreditEarned != 0 || out.CreditBalance != 20 || *out.CorrectOptionID != right || out.Pokemon == nil {
		t.Fatalf("%+v", out)
	}
	if _, err := e.svc.Answer(t.Context(), "u1", id, right); !errors.Is(err, ErrAlreadyAnswered) {
		t.Fatal(err)
	}
	if again := e.answer(t, "u1", id, wrong[0]); again.Result != ResultWrong || e.balance(t, "u1") != 20 {
		t.Fatalf("%+v", again)
	}
}

func TestAnswer_RetryOfAPlan(t *testing.T) {
	e := newEnv(t, "u1")
	e.plan.retries = 2
	id, right, wrong := e.quiz(t, 2)

	out := e.answer(t, "u1", id, wrong[0])
	if out.Result != ResultWrongRetry || out.AttemptsLeft != 2 || out.CorrectOptionID != nil || out.Pokemon != nil || out.Daily.Used != 1 {
		t.Fatalf("first: %+v", out)
	}
	// The plan ends: the attempts were fixed at the first answer.
	e.plan.retries = 0
	if out = e.answer(t, "u1", id, wrong[0]); out.Result != ResultWrongRetry || out.AttemptsLeft != 2 {
		t.Fatalf("resend: %+v", out)
	}
	list, err := e.svc.Random(t.Context(), "u1", 10)
	if err != nil || len(list.Items) != 1 || list.Items[0].AttemptsLeft != 2 || !slices.Equal(list.Items[0].WrongOptionIDs, wrong[:1]) {
		t.Fatalf("%+v %v", list, err)
	}
	if out = e.answer(t, "u1", id, wrong[1]); out.AttemptsLeft != 1 {
		t.Fatalf("second: %+v", out)
	}
	out = e.answer(t, "u1", id, right)
	if out.Result != ResultCorrect || out.CreditEarned != 5 || out.CreditBalance != 25 || out.Daily.Used != 1 {
		t.Fatalf("third: %+v", out)
	}
	if e.count(t, "SELECT COUNT(*) FROM credit_entries WHERE reason = 'quiz_retry_correct' AND amount = 5") != 1 ||
		e.count(t, "SELECT COUNT(*) FROM events WHERE name = 'quiz_answered'") != 3 {
		t.Fatal("ledger or events")
	}
	// An earlier choice of a finished quiz is another choice.
	if _, err := e.svc.Answer(t.Context(), "u1", id, wrong[0]); !errors.Is(err, ErrAlreadyAnswered) {
		t.Fatal(err)
	}
}

func TestAnswer_LastRetryWrong(t *testing.T) {
	e := newEnv(t, "u1")
	e.plan.retries = 1
	id, right, wrong := e.quiz(t, 2)
	e.answer(t, "u1", id, wrong[0])
	out := e.answer(t, "u1", id, wrong[1])
	if out.Result != ResultWrong || out.AttemptsLeft != 0 || *out.CorrectOptionID != right || out.CreditEarned != 0 {
		t.Fatalf("%+v", out)
	}
}

func TestAnswer_ParallelRequestsPayOnce(t *testing.T) {
	e := newEnv(t, "u1", "u2")
	e.plan.retries = 1
	id, right, wrong := e.quiz(t, 3)
	run := func(user string, choice func(int) int64) (ok int) {
		var wg sync.WaitGroup
		var mu sync.Mutex
		for i := range 20 {
			wg.Go(func() {
				out, err := e.svc.Answer(context.Background(), user, id, choice(i))
				if err != nil && !errors.Is(err, ErrAlreadyAnswered) {
					t.Error(err)
					return
				}
				if err == nil && out.Result == ResultCorrect {
					mu.Lock()
					ok++
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		return ok
	}
	if n := run("u1", func(int) int64 { return right }); n != 20 {
		t.Fatalf("%d of 20 read the result", n)
	}
	// Different choices at once: whatever the order, at most one payment.
	run("u2", func(i int) int64 { return append(slices.Clone(wrong), right)[i%4] })
	for _, u := range []string{"u1", "u2"} {
		paid := e.count(t, "SELECT COUNT(*) FROM credit_entries WHERE user_id = ? AND reason LIKE 'quiz%'", u)
		if u == "u1" && paid != 1 || paid > 1 {
			t.Fatalf("%s paid %d times", u, paid)
		}
		if n := e.count(t, "SELECT COUNT(*) FROM events WHERE user_id = ?", u); n < 1 || n > 2 || (u == "u1" && n != 1) {
			t.Fatalf("%s: %d events", u, n)
		}
	}
	if e.balance(t, "u1") != 30 {
		t.Fatal(e.balance(t, "u1"))
	}
}

func TestAnswer_DailyLimitResetsAtVietnamMidnight(t *testing.T) {
	e := newEnv(t, "u1")
	e.svc.cfg.DailyLimit = 2
	e.plan.retries = 1
	first, _, firstWrong := e.quiz(t, 1)
	second, secondRight, _ := e.quiz(t, 2)
	third, thirdRight, _ := e.quiz(t, 3)

	// 23:59:59 in Vietnam on the 28th.
	e.clk.set(time.Date(2026, 12, 28, 16, 59, 59, 0, time.UTC))
	e.answer(t, "u1", first, firstWrong[0])
	e.answer(t, "u1", second, secondRight)
	_, err := e.svc.Answer(t.Context(), "u1", third, thirdRight)
	var limit *DailyLimitError
	if !errors.As(err, &limit) || !limit.ResetsAt.Equal(time.Date(2026, 12, 28, 17, 0, 0, 0, time.UTC)) || limit.Error() == "" {
		t.Fatal(err)
	}
	// The open quiz is still offered and can be retried; no new one is.
	list, err := e.svc.Random(t.Context(), "u1", 10)
	if err != nil || len(list.Items) != 1 || list.Items[0].ID != first || list.EmptyReason != nil ||
		list.Daily != (Daily{Limit: 2, Used: 2, ResetsAt: "2026-12-28T17:00:00Z"}) {
		t.Fatalf("%+v %v", list, err)
	}
	if out := e.answer(t, "u1", first, firstWrong[1]); out.Result != ResultWrong || out.Daily.Used != 2 {
		t.Fatalf("%+v", out)
	}
	list, err = e.svc.Random(t.Context(), "u1", 10)
	if err != nil || len(list.Items) != 0 || list.EmptyReason == nil || *list.EmptyReason != EmptyDailyLimit {
		t.Fatalf("%+v %v", list, err)
	}
	// Midnight in Vietnam.
	e.clk.set(time.Date(2026, 12, 28, 17, 0, 0, 0, time.UTC))
	list, err = e.svc.Random(t.Context(), "u1", 10)
	if err != nil || len(list.Items) != 1 || list.Items[0].ID != third || list.Daily.Used != 0 || list.Daily.ResetsAt != "2026-12-29T17:00:00Z" {
		t.Fatalf("%+v %v", list, err)
	}
	if out := e.answer(t, "u1", third, thirdRight); out.Daily.Used != 1 {
		t.Fatalf("%+v", out)
	}
	if list, _ = e.svc.Random(t.Context(), "u1", 10); *list.EmptyReason != EmptyNoQuiz {
		t.Fatalf("%+v", list)
	}
}

func TestAnswer_QuizSwitchedOffMidPlay(t *testing.T) {
	e := newEnv(t, "u1", "u2")
	e.plan.retries = 1
	id, right, wrong := e.quiz(t, 1)
	done, doneRight, doneWrong := e.quiz(t, 2)
	e.answer(t, "u1", id, wrong[0])
	e.answer(t, "u1", done, doneRight)
	for _, q := range []int64{id, done} {
		if err := e.svc.SetEnabled(t.Context(), q, false); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string][3]any{
		"new choice":                {"u1", id, right},
		"resend of an open quiz":    {"u1", id, wrong[0]},
		"first answer":              {"u2", id, right},
		"other choice when done":    {"u1", done, doneWrong[0]},
		"unknown option":            {"u1", id, int64(999)},
		"quiz that does not exist":  {"u1", int64(999), right},
		"another user's final pick": {"u2", done, doneRight},
	} {
		if _, err := e.svc.Answer(t.Context(), c[0].(string), c[1].(int64), c[2].(int64)); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The result already earned can still be read.
	if out := e.answer(t, "u1", done, doneRight); out.Result != ResultCorrect || out.CreditBalance != 30 {
		t.Fatalf("%+v", out)
	}
	if list, err := e.svc.Random(t.Context(), "u1", 10); err != nil || len(list.Items) != 0 || *list.EmptyReason != EmptyNoQuiz {
		t.Fatalf("%+v %v", list, err)
	}
}

type brokenRecorder struct{}

func (brokenRecorder) Record(context.Context, *sql.Tx, events.Event) error {
	return errors.New("disk full")
}

func TestAnswer_FailedEventUndoesAnswerAndCredit(t *testing.T) {
	e := newEnv(t, "u1")
	id, right, _ := e.quiz(t, 1)
	e.svc.recorder = brokenRecorder{}
	if _, err := e.svc.Answer(t.Context(), "u1", id, right); err == nil {
		t.Fatal("answered")
	}
	if e.count(t, "SELECT (SELECT COUNT(*) FROM quiz_answers) + (SELECT COUNT(*) FROM credit_entries) + (SELECT COUNT(*) FROM events)") != 0 {
		t.Fatal("something was written")
	}
}

func TestAnswer_Errors(t *testing.T) {
	e := newEnv(t, "u1")
	id, right, _ := e.quiz(t, 1)
	_, other, _ := e.quiz(t, 2)
	if _, err := e.svc.Answer(t.Context(), "u1", id, other); !errors.Is(err, ErrUnknownOption) {
		t.Fatal(err)
	}
	if _, err := e.svc.Answer(t.Context(), "gone", id, right); !errors.Is(err, credit.ErrUnknownUser) {
		t.Fatal(err)
	}
	e.plan.err = errors.New("no plans")
	if _, err := e.svc.Answer(t.Context(), "u1", id, right); err == nil {
		t.Fatal("answered without entitlements")
	}
	if _, err := e.svc.Random(t.Context(), "u1", 10); err == nil {
		t.Fatal("listed without entitlements")
	}
}

func TestAnswer_NoCreditConfigured(t *testing.T) {
	e := newEnv(t, "u1")
	e.svc.cfg.Credit = 0
	id, right, _ := e.quiz(t, 1)
	if out := e.answer(t, "u1", id, right); out.Result != ResultCorrect || out.CreditEarned != 0 || out.CreditBalance != 20 {
		t.Fatalf("%+v", out)
	}
}

func TestRandom_LimitAndRandomOrder(t *testing.T) {
	e := newEnv(t, "u1")
	for i := range 4 {
		e.quiz(t, int64(i+1))
	}
	list, err := e.svc.Random(t.Context(), "u1", 3)
	if err != nil || len(list.Items) != 3 || list.EmptyReason != nil {
		t.Fatalf("%+v %v", list, err)
	}
	e.svc.cfg.DailyLimit = 1
	if list, _ = e.svc.Random(t.Context(), "u1", 10); len(list.Items) != 1 {
		t.Fatalf("over what is left of the day: %+v", list)
	}
}

// Option ids follow a random order, so neither the position of the right answer
// nor its id can be guessed.
func TestCreate_ShufflesTheOptions(t *testing.T) {
	e := newEnv(t)
	positions := map[int]bool{}
	for range 60 {
		id, right, _ := e.quiz(t, 1)
		_, options, err := e.svc.Get(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		positions[slices.IndexFunc(options, func(o db.QuizOption) bool { return o.ID == right })] = true
	}
	if len(positions) != 4 {
		t.Fatal("the right answer is only at ", positions)
	}
}

func TestCreate_Refusals(t *testing.T) {
	e := newEnv(t)
	good := []string{"ivysaur", "venusaur", "charmander"}
	opaque := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for i := range opaque.Pix {
		opaque.Pix[i] = 255
	}
	if err := e.files.Save(6, encodePNG(t, opaque), artwork(t)); err != nil {
		t.Fatal(err)
	}
	if err := e.db.SetImageStatus(t.Context(), 5, images.StatusPending); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(e.files.Dir, "artwork", "4.png")); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		id    int64
		wrong []string
		want  error
	}{
		"unknown pokemon":   {99, good, ErrUnknownPokemon},
		"two names":         {1, good[:2], ErrInvalidNames},
		"four names":        {1, append(slices.Clone(good), "charizard"), ErrInvalidNames},
		"same name twice":   {1, []string{"ivysaur", "ivysaur", "venusaur"}, ErrInvalidNames},
		"includes answer":   {1, []string{"bulbasaur", "ivysaur", "venusaur"}, ErrInvalidNames},
		"made up name":      {1, []string{"agumon", "ivysaur", "venusaur"}, ErrInvalidNames},
		"artwork pending":   {5, good, ErrNoArtwork},
		"artwork file gone": {4, []string{"ivysaur", "venusaur", "bulbasaur"}, ErrNoArtwork},
		"opaque background": {6, good, ErrNoTransparency},
		"id zero":           {0, good, ErrUnknownPokemon},
	} {
		if _, err := e.svc.Create(t.Context(), c.id, c.wrong, true); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if e.count(t, "SELECT COUNT(*) FROM quizzes") != 0 {
		t.Fatal("a quiz was created")
	}
	if left, _ := os.ReadDir(filepath.Join(e.files.Dir, "quiz")); len(left) != 0 {
		t.Fatal("silhouettes left behind: ", left)
	}
}

func TestCreate_HiddenPokemonIsRefused(t *testing.T) {
	e := newEnv(t)
	// A sync without charizard hides it.
	items := make([]db.CatalogItem, 5)
	for i := range items {
		items[i] = db.CatalogItem{ID: int64(i + 1), Name: pokemonNames[i]}
	}
	if err := e.db.ApplyCatalog(t.Context(), items, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Create(t.Context(), 6, []string{"ivysaur", "venusaur", "charmander"}, true); !errors.Is(err, ErrUnknownPokemon) {
		t.Fatal(err)
	}
	if _, err := e.svc.Create(t.Context(), 1, []string{"ivysaur", "venusaur", "charizard"}, true); !errors.Is(err, ErrInvalidNames) {
		t.Fatal(err)
	}
}

func TestCreate_FailedInsertRemovesTheFile(t *testing.T) {
	e := newEnv(t)
	if _, err := e.db.Write.ExecContext(t.Context(), "DROP TABLE quiz_options"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Create(t.Context(), 1, []string{"ivysaur", "venusaur", "charmander"}, true); err == nil {
		t.Fatal("created")
	}
	if left, _ := os.ReadDir(filepath.Join(e.files.Dir, "quiz")); len(left) != 0 {
		t.Fatal(left)
	}
}

func TestManage_ListGetAndSwitch(t *testing.T) {
	e := newEnv(t, "u1", "u2")
	id, right, wrong := e.quiz(t, 1)
	e.answer(t, "u1", id, right)
	e.answer(t, "u2", id, wrong[0])
	id2, _, _ := e.quiz(t, 2)
	list, err := e.svc.Quizzes(t.Context(), 0, "", 10)
	if err != nil || len(list) != 2 || list[0].ID != id2 || list[1].Answered != 2 || list[1].Correct != 1 || list[1].PokemonName != "bulbasaur" || !list[1].Enabled {
		t.Fatalf("%+v %v", list, err)
	}
	if list, _ = e.svc.Quizzes(t.Context(), id2, "", 10); len(list) != 1 || list[0].ID != id {
		t.Fatalf("%+v", list)
	}
	q, _, err := e.svc.Get(t.Context(), id)
	if err != nil || e.svc.ImageURL(q) != "https://x.test/images/quiz/"+q.Silhouette {
		t.Fatal(q, err)
	}
	if _, _, err := e.svc.Get(t.Context(), 999); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := e.svc.SetEnabled(t.Context(), 999, true); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestSilhouetteJob_DrawsMissingFilesAgain(t *testing.T) {
	e := newEnv(t)
	id, _, _ := e.quiz(t, 1)
	id2, _, _ := e.quiz(t, 2)
	q, _, _ := e.svc.Get(t.Context(), id)
	q2, _, _ := e.svc.Get(t.Context(), id2)
	path := filepath.Join(e.files.Dir, "quiz", q.Silhouette)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// As after a restore: the images are gone, the artwork of one quiz too.
	for _, p := range []string{path, filepath.Join(e.files.Dir, "quiz", q2.Silhouette), filepath.Join(e.files.Dir, "artwork", "2.png")} {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	job := &SilhouetteJob{Service: e.svc, Interval: time.Millisecond, Log: slog.New(slog.DiscardHandler)}
	go func() { defer close(done); job.Run(ctx) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(10 * time.Second)
	for !e.files.HasSilhouette(q.Silhouette) {
		if time.Now().After(deadline) {
			t.Fatal("not drawn")
		}
		time.Sleep(time.Millisecond)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("different silhouette", err)
	}
	// The artwork is asked for again, and drawn once it is back.
	for e.count(t, "SELECT COUNT(*) FROM pokemon WHERE id = 2 AND image_status = 'pending'") != 1 {
		if time.Now().After(deadline) {
			t.Fatal("artwork not requested")
		}
		time.Sleep(time.Millisecond)
	}
	if err := e.files.Save(2, artwork(t), artwork(t)); err != nil {
		t.Fatal(err)
	}
	for !e.files.HasSilhouette(q2.Silhouette) {
		if time.Now().After(deadline) {
			t.Fatal("second not drawn")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestWithoutImageCacheNothingIsCreated(t *testing.T) {
	e := newEnv(t)
	e.svc.files = nil
	if _, err := e.svc.Create(t.Context(), 1, nil, true); !errors.Is(err, ErrNoImages) {
		t.Fatal(err)
	}
	if _, _, err := e.svc.Restore(t.Context()); !errors.Is(err, ErrNoImages) {
		t.Fatal(err)
	}
}

func TestSilhouette_OneColourAlphaKeptNoMetadata(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	for y := range 10 {
		for x := range 10 {
			src.SetNRGBA(x, y, color.NRGBA{R: 250, G: uint8(x * 20), B: uint8(y * 20), A: uint8(x * 28)}) // x = 0 is transparent
		}
	}
	// A text chunk, after IHDR, that must not survive.
	data := encodePNG(t, src)
	chunk := []byte("tEXtName\x00Pikachu")
	text := binary.BigEndian.AppendUint32(nil, uint32(len(chunk)-4))
	text = binary.BigEndian.AppendUint32(append(text, chunk...), crc32.ChecksumIEEE(chunk))
	data = slices.Concat(data[:33], text, data[33:])
	out, err := Silhouette(data)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out, []byte("Pikachu")) {
		t.Fatal("metadata")
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	got, ok := img.(*image.NRGBA)
	if !ok {
		t.Fatalf("%T", img)
	}
	for y := range 10 {
		for x := range 10 {
			c := got.NRGBAAt(x, y)
			if c.A != uint8(x*28) || c.R != silhouetteColor.R || c.G != silhouetteColor.G || c.B != silhouetteColor.B {
				t.Fatalf("(%d,%d) = %v", x, y, c)
			}
		}
	}
	// Only the chunks a picture needs.
	for i := 8; i+8 <= len(out); {
		n := int(out[i])<<24 | int(out[i+1])<<16 | int(out[i+2])<<8 | int(out[i+3])
		if kind := string(out[i+4 : i+8]); !slices.Contains([]string{"IHDR", "IDAT", "IEND"}, kind) {
			t.Fatal("chunk ", kind)
		}
		i += 12 + n
	}
}

func TestSilhouette_PaletteAndOffsetImages(t *testing.T) {
	p := image.NewPaletted(image.Rect(0, 0, 8, 8), color.Palette{color.NRGBA{}, color.NRGBA{R: 255, A: 255}})
	p.SetColorIndex(3, 3, 1)
	if _, err := Silhouette(encodePNG(t, p)); err != nil {
		t.Fatal(err)
	}
}

func TestSilhouette_Refusals(t *testing.T) {
	filled := func(w, h, transparent int) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for i := range w * h {
			if i >= transparent {
				img.SetNRGBA(i%w, i/w, color.NRGBA{R: 1, A: 255})
			}
		}
		return encodePNG(t, img)
	}
	for name, src := range map[string][]byte{
		"opaque":           filled(10, 10, 0),
		"9% transparent":   filled(10, 10, 9),
		"nothing visible":  filled(10, 10, 100),
		"too wide":         filled(maxSourceSide+1, 1, 1),
		"too high":         filled(1, maxSourceSide+1, 1),
		"not a png":        []byte("GIF89a"),
		"truncated":        filled(10, 10, 50)[:40],
		"too many bytes":   make([]byte, maxSourceBytes+1),
		"jpeg-like opaque": encodePNG(t, image.NewGray(image.Rect(0, 0, 4, 4))),
	} {
		if _, err := Silhouette(src); err == nil {
			t.Error(name, ": accepted")
		}
	}
	if _, err := Silhouette(filled(10, 10, 10)); err != nil {
		t.Error("10% transparent: ", err)
	}
	if _, err := Silhouette(filled(10, 10, 0)); !errors.Is(err, ErrNoTransparency) {
		t.Error(err)
	}
}

func TestEntitlements_DefaultGivesNothing(t *testing.T) {
	if n, err := (NoEntitlements{}).QuizRetries(t.Context(), strconv.Itoa(1)); n != 0 || err != nil {
		t.Fatal(n, err)
	}
}
