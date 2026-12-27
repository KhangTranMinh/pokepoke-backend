package chatbot

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/server"
)

// tokenIsUser treats the bearer token as the user id.
type tokenIsUser struct{}

func (tokenIsUser) Authenticate(_ context.Context, token string) (auth.Principal, error) {
	if token == "" {
		return auth.Principal{}, auth.ErrUnauthorized
	}
	return auth.Principal{UserID: token}, nil
}

type flagSet map[string]bool

func (f flagSet) Enabled(_ context.Context, key string, s flags.Subject) bool {
	return f[key] && s.UserID != ""
}

// failingStore makes reading the favourites fail when told to.
type failingStore struct {
	*db.DB
	fail bool
}

func (s *failingStore) ListFavourites(ctx context.Context, userID string) ([]db.FavouriteRow, error) {
	if s.fail {
		return nil, errors.New("disk on fire")
	}
	return s.DB.ListFavourites(ctx, userID)
}

type apiEnv struct {
	t       *testing.T
	db      *db.DB
	path    string
	clk     *testClock
	credits *credit.Service
	store   *failingStore
	svc     *Service
	flags   flagSet
	logs    *bytes.Buffer
	handler http.Handler
}

func newAPI(t *testing.T, welcome, cost int64, users ...string) *apiEnv {
	t.Helper()
	ctx := context.Background()
	e := &apiEnv{t: t, path: filepath.Join(t.TempDir(), "chatbot.db"), clk: &testClock{}, logs: &bytes.Buffer{},
		flags: flagSet{flags.Chatbot: true, flags.Quiz: true, flags.Topup: true}}
	e.clk.advance(time.Duration(time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC).UnixMilli()) * time.Millisecond)
	d, err := db.Open(ctx, e.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	e.db = d
	if err := d.ApplyCatalog(ctx, []db.CatalogItem{{ID: 25, Name: "pikachu"}, {ID: 26, Name: "raichu"}}, 1); err != nil {
		t.Fatal(err)
	}
	for id, name := range map[int64]string{25: "pikachu", 26: "raichu"} {
		payload := fmt.Sprintf(`{"id":%d,"name":%q,"types":["electric"],"stats":[{"name":"speed","baseValue":90}],`+
			`"evolutionChain":{"pokemon":{"id":%d,"name":%q},"condition":null,"evolvesTo":[]}}`, id, name, id, name)
		if err := d.SaveDetail(ctx, id, payload, 2, `["electric"]`); err != nil {
			t.Fatal(err)
		}
	}
	for _, u := range users {
		if _, err := d.Write.ExecContext(ctx, `INSERT INTO users (id, email, display_name, created_at) VALUES (?, ?, ?, 1)`,
			u, u+"@example.com", u); err != nil {
			t.Fatal(err)
		}
	}
	log := slog.New(slog.NewJSONHandler(e.logs, nil))
	engine, err := NewEngine(d, e.clk, "https://img.test/images", first{}, log)
	if err != nil {
		t.Fatal(err)
	}
	e.store = &failingStore{DB: d}
	e.credits = credit.NewService(d, welcome, e.clk, log)
	e.svc = NewService(engine, e.store, e.credits, events.NewService(d, e.clk), cost, e.clk)
	// The real middleware chain, so the request log is checked too.
	e.handler = server.NewHandler(log, d, NewHandler(e.svc, tokenIsUser{}, e.flags, log).Register)
	return e
}

func (e *apiEnv) do(method, path, user, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if user != "" {
		req.Header.Set("Authorization", "Bearer "+user)
	}
	req.Header.Set("X-Installation-Id", "11111111-1111-4111-8111-111111111111")
	req.Header.Set("X-Session-Id", "22222222-2222-4222-8222-222222222222")
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

func msg(n int) string { return fmt.Sprintf("b7c1d9a2-54b7-4b7e-9a53-%012d", n) }

func body(messageID, text string) string {
	b, _ := json.Marshal(map[string]any{"messageId": messageID, "text": text, "context": nil})
	return string(b)
}

type sent struct {
	Intent      string            `json:"intent"`
	Bubbles     []json.RawMessage `json:"bubbles"`
	Suggestions []string          `json:"suggestions"`
	Actions     []string          `json:"actions"`
	Context     string            `json:"context"`
	Cost        int64             `json:"creditCost"`
	Balance     int64             `json:"creditBalance"`
}

func (e *apiEnv) send(user, messageID, text string) sent {
	e.t.Helper()
	rec := e.do(http.MethodPost, "/v1/chatbot", user, body(messageID, text))
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		e.t.Fatal(rec.Code, rec.Header(), rec.Body)
	}
	var out sent
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		e.t.Fatal(err, rec.Body)
	}
	return out
}

func (e *apiEnv) count(query string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.db.Read.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

const (
	charges  = "SELECT COUNT(*) FROM credit_entries WHERE reason = 'chatbot_question'"
	replies  = "SELECT COUNT(*) FROM chatbot_replies"
	asked    = "SELECT COUNT(*) FROM events WHERE name = 'chatbot_asked' AND json_extract(properties, '$.intent') = ?"
	depleted = "SELECT COUNT(*) FROM events WHERE name = 'credit_depleted' AND properties = '{}'"
)

func jsonKeys(t *testing.T, raw []byte) []string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err, string(raw))
	}
	return slices.Sorted(maps.Keys(m))
}

func TestHandler_IntroJSON(t *testing.T) {
	e := newAPI(t, 20, 1, "u1")
	rec := e.do(http.MethodGet, "/v1/chatbot/intro", "u1", "")
	want := `{"bubbles":[{"type":"text","text":"` + e.svc.engine.rules.file.Intro + `"}],` +
		`"suggestions":["Pikachu hệ gì?","So sánh Pikachu và Raichu","Pokémon hệ lửa","Pokémon ngẫu nhiên"],"creditCost":1,"creditBalance":20}`
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != want {
		t.Fatal(rec.Code, got)
	}
}

func TestHandler_AnsweredQuestionIsChargedStoredAndRecorded(t *testing.T) {
	e := newAPI(t, 20, 1, "u1")
	rec := e.do(http.MethodPost, "/v1/chatbot", "u1", body(msg(1), "  Pikachu hệ gì  "))
	want := []string{"actions", "bubbles", "context", "creditBalance", "creditCost", "intent", "suggestions"}
	if rec.Code != http.StatusOK || !slices.Equal(jsonKeys(t, rec.Body.Bytes()), want) || !strings.Contains(rec.Body.String(), `"actions":[]`) {
		t.Fatal(rec.Code, rec.Body)
	}
	out := e.send("u1", msg(1), "Pikachu hệ gì")
	if out.Intent != "type_of" || out.Cost != 1 || out.Balance != 19 || len(out.Bubbles) != 2 || out.Context == "" {
		t.Fatalf("%+v", out)
	}
	if e.count(charges) != 1 || e.count(replies) != 1 || e.count(asked, "type_of") != 1 || e.count(depleted) != 0 {
		t.Fatal(e.count(charges), e.count(replies), e.count(asked, "type_of"))
	}
	if e.count("SELECT COUNT(*) FROM events WHERE user_id = 'u1' AND source = 'server' AND installation_id = "+
		"'11111111-1111-4111-8111-111111111111' AND session_id = '22222222-2222-4222-8222-222222222222'") != 1 {
		t.Fatal("event without client")
	}
	if e.count("SELECT COUNT(*) FROM credit_entries WHERE idempotency_key = 'chatbot:' || ? AND amount = -1", msg(1)) != 1 {
		t.Fatal("ledger key")
	}
}

func TestHandler_ResendReadsTheFirstAnswerWithTheCurrentBalance(t *testing.T) {
	e := newAPI(t, 20, 1, "u1", "u2")
	id := "B7C1D9A2-54B7-4B7E-9A53-1F0F7A1D2C33"
	firstBody := e.do(http.MethodPost, "/v1/chatbot", "u1", body(id, "Pikachu hệ gì")).Body.String()
	// Another text, and the id in lower case: still the same message.
	again := e.do(http.MethodPost, "/v1/chatbot", "u1", body(strings.ToLower(id), "tốc độ của Raichu")).Body.String()
	if again != firstBody {
		t.Fatal(firstBody, again)
	}
	if _, err := e.credits.Adjust(context.Background(), "u1", 100, "n", "nonce", "admin", ""); err != nil {
		t.Fatal(err)
	}
	later := e.do(http.MethodPost, "/v1/chatbot", "u1", body(id, "Pikachu hệ gì")).Body.String()
	if later != strings.Replace(firstBody, `"creditBalance":19`, `"creditBalance":119`, 1) {
		t.Fatal(firstBody, later)
	}
	if e.count(charges) != 1 || e.count(replies) != 1 || e.count(asked, "type_of") != 1 {
		t.Fatal("charged or recorded twice")
	}
	// The same id of another user is another message.
	other := e.send("u2", strings.ToLower(id), "tốc độ của Raichu")
	if other.Intent != "single_stat" || other.Balance != 19 || e.count(charges) != 2 {
		t.Fatalf("%+v", other)
	}
}

func TestHandler_ParallelSendsChargeOnce(t *testing.T) {
	e := newAPI(t, 1, 1, "u1")
	const n = 20
	bodies := make([]string, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			bodies[i] = e.do(http.MethodPost, "/v1/chatbot", "u1", body(msg(1), "Pikachu hệ gì")).Body.String()
		}()
	}
	wg.Wait()
	for _, b := range bodies {
		if b != bodies[0] || !strings.Contains(b, `"intent":"type_of"`) || !strings.Contains(b, `"creditBalance":0`) {
			t.Fatal(bodies[0], b)
		}
	}
	if e.count(charges) != 1 || e.count(replies) != 1 || e.count(asked, "type_of") != 1 || e.count(depleted) != 1 {
		t.Fatal(e.count(charges), e.count(replies), e.count(asked, "type_of"), e.count(depleted))
	}
}

func TestHandler_FreeAnswersAreNotCharged(t *testing.T) {
	e := newAPI(t, 0, 1, "u1")
	for i, text := range []string{"xin chào", "thời tiết hôm nay thế nào", "tiến hóa thành gì", "khắc chế của Pikachu"} {
		out := e.send("u1", msg(i), text)
		if out.Cost != 0 || out.Balance != 0 || out.Intent == IntentInsufficientCredit {
			t.Fatalf("%q: %+v", text, out)
		}
		if again := e.send("u1", msg(i), text); again.Intent != out.Intent {
			t.Fatalf("%q: %+v", text, again)
		}
	}
	if e.count(charges) != 0 || e.count(replies) != 4 || e.count(asked, "greeting") != 1 || e.count(depleted) != 0 {
		t.Fatal(e.count(charges), e.count(replies), e.count(asked, "greeting"))
	}
}

func TestHandler_InsufficientCreditIsNotStoredSoTheMessageCanBeSentAgain(t *testing.T) {
	e := newAPI(t, 0, 1, "u1")
	req := `{"messageId":"` + msg(1) + `","text":"Pikachu hệ gì","context":"eyJwIjoyNn0"}`
	rec := e.do(http.MethodPost, "/v1/chatbot", "u1", req)
	want := `{"intent":"insufficient_credit","bubbles":[{"type":"text","text":"Bạn đã hết credit"}],"suggestions":[],` +
		`"actions":["open_quiz","open_topup"],"context":"eyJwIjoyNn0","creditCost":0,"creditBalance":0}`
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != want {
		t.Fatal(rec.Code, got)
	}
	if e.count("SELECT COUNT(*) FROM credit_entries") != 0 || e.count(replies) != 0 || e.count(asked, IntentInsufficientCredit) != 1 {
		t.Fatal("insufficient wrote something")
	}
	if _, err := e.credits.Adjust(context.Background(), "u1", 1, "n", "nonce", "admin", ""); err != nil {
		t.Fatal(err)
	}
	if out := e.send("u1", msg(1), "Pikachu hệ gì"); out.Intent != "type_of" || out.Cost != 1 || out.Balance != 0 {
		t.Fatalf("%+v", out)
	}
	if e.count(charges) != 1 || e.count(depleted) != 1 {
		t.Fatal(e.count(charges), e.count(depleted))
	}
	// Paid for already: readable with an empty balance.
	if out := e.send("u1", msg(1), "Pikachu hệ gì"); out.Intent != "type_of" || e.count(depleted) != 1 {
		t.Fatalf("%+v", out)
	}
}

func TestHandler_ActionsFollowTheFlagsOfTheUser(t *testing.T) {
	e := newAPI(t, 0, 1, "u1")
	e.flags[flags.Topup] = false
	if out := e.send("u1", msg(1), "Pikachu hệ gì"); !slices.Equal(out.Actions, []string{ActionOpenQuiz}) {
		t.Fatalf("%+v", out)
	}
	e.flags[flags.Quiz] = false
	if rec := e.do(http.MethodPost, "/v1/chatbot", "u1", body(msg(2), "Pikachu hệ gì")); !strings.Contains(rec.Body.String(), `"actions":[]`) {
		t.Fatal(rec.Body)
	}
}

func TestHandler_PriceAboveTheBalanceAndFreeChatbot(t *testing.T) {
	e := newAPI(t, 2, 3, "u1")
	if out := e.send("u1", msg(1), "Pikachu hệ gì"); out.Intent != IntentInsufficientCredit || out.Balance != 2 {
		t.Fatalf("%+v", out)
	}
	e = newAPI(t, 0, 0, "u1")
	if out := e.send("u1", msg(1), "Pikachu hệ gì"); out.Intent != "type_of" || out.Cost != 0 {
		t.Fatalf("%+v", out)
	}
	if e.count("SELECT COUNT(*) FROM credit_entries") != 0 || e.count(depleted) != 0 {
		t.Fatal("free chatbot touched the ledger")
	}
}

func TestHandler_AnExpiredMessageIsANewOne(t *testing.T) {
	e := newAPI(t, 20, 1, "u1")
	e.send("u1", msg(1), "Pikachu hệ gì")
	e.clk.advance(ReplyTTL - time.Millisecond)
	if out := e.send("u1", msg(1), "Pikachu hệ gì"); out.Balance != 19 {
		t.Fatalf("%+v", out)
	}
	if n, err := e.svc.CleanupExpired(context.Background()); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	e.clk.advance(time.Millisecond)
	if out := e.send("u1", msg(1), "tốc độ của Raichu"); out.Intent != "single_stat" || out.Balance != 18 {
		t.Fatalf("%+v", out)
	}
	if e.count(charges) != 2 || e.count(replies) != 1 {
		t.Fatal(e.count(charges), e.count(replies))
	}
	e.clk.advance(ReplyTTL)
	if n, err := e.svc.CleanupExpired(context.Background()); err != nil || n != 1 || e.count(replies) != 0 {
		t.Fatal(n, err)
	}
}

func TestHandler_AFailedAnswerChargesNothing(t *testing.T) {
	e := newAPI(t, 20, 1, "u1")
	e.store.fail = true
	rec := e.do(http.MethodPost, "/v1/chatbot", "u1", body(msg(1), "Pokemon yêu thích của tôi"))
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "fire") {
		t.Fatal(rec.Code, rec.Body)
	}
	for _, table := range []string{"chatbot_replies", "credit_accounts", "credit_entries", "events"} {
		if e.count("SELECT COUNT(*) FROM "+table) != 0 {
			t.Fatal(table, " written")
		}
	}
}

// A failure inside the transaction takes the charge back with it.
func TestHandler_NothingIsKeptWhenStoringFails(t *testing.T) {
	e := newAPI(t, 20, 1, "u1")
	if _, err := e.db.Write.ExecContext(context.Background(), "DROP TABLE events"); err != nil {
		t.Fatal(err)
	}
	if rec := e.do(http.MethodPost, "/v1/chatbot", "u1", body(msg(1), "Pikachu hệ gì")); rec.Code != http.StatusInternalServerError {
		t.Fatal(rec.Code, rec.Body)
	}
	if e.count(replies) != 0 || e.count("SELECT COUNT(*) FROM credit_entries") != 0 {
		t.Fatal("half written")
	}
}

func TestHandler_BrokenContextIsIgnored(t *testing.T) {
	e := newAPI(t, 20, 1, "u1")
	for i, c := range []string{`5`, `{"p":25}`, `[1]`, `true`, `"!!!"`, `"` + strings.Repeat("a", 600) + `"`} {
		rec := e.do(http.MethodPost, "/v1/chatbot", "u1", `{"messageId":"`+msg(i)+`","text":"Pikachu hệ gì","context":`+c+`}`)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"intent":"type_of"`) {
			t.Fatal(c, rec.Code, rec.Body)
		}
	}
	// A good one is used: the follow-up knows the Pokémon.
	first := e.send("u1", msg(10), "Pikachu hệ gì")
	rec := e.do(http.MethodPost, "/v1/chatbot", "u1", `{"messageId":"`+msg(11)+`","text":"còn chỉ số","context":"`+first.Context+`"}`)
	if !strings.Contains(rec.Body.String(), `"intent":"stats"`) {
		t.Fatal(rec.Body)
	}
}

func TestHandler_Refusals(t *testing.T) {
	e := newAPI(t, 20, 1, "u1")
	for name, c := range map[string]struct{ body, want string }{
		"no id":        {`{"text":"hi"}`, `"fields":["messageId"]`},
		"bad id":       {body("123", "hi"), `"fields":["messageId"]`},
		"no text":      {`{"messageId":"` + msg(1) + `"}`, `"fields":["text"]`},
		"blank text":   {body(msg(1), "  \n "), `"fields":["text"]`},
		"long text":    {body(msg(1), strings.Repeat("ộ", 201)), `"fields":["text"]`},
		"not json":     {`hello`, `"code":"invalid_body"`},
		"number text":  {`{"messageId":"` + msg(1) + `","text":1}`, `"code":"invalid_body"`},
		"both invalid": {`{}`, `"fields":["messageId","text"]`},
	} {
		rec := e.do(http.MethodPost, "/v1/chatbot", "u1", c.body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), c.want) {
			t.Error(name, rec.Code, rec.Body)
		}
	}
	if rec := e.do(http.MethodPost, "/v1/chatbot", "u1", body(msg(1), "  "+strings.Repeat("ộ", 200)+"  ")); rec.Code != http.StatusOK {
		t.Error("200 characters", rec.Code, rec.Body)
	}
	for _, path := range []string{"GET /v1/chatbot/intro", "POST /v1/chatbot"} {
		method, p, _ := strings.Cut(path, " ")
		if rec := e.do(method, p, "", body(msg(2), "hi")); rec.Code != http.StatusUnauthorized {
			t.Error(path, rec.Code)
		}
		// Deleted while the token was still valid.
		if rec := e.do(method, p, "gone", body(msg(2), "hi")); rec.Code != http.StatusUnauthorized {
			t.Error(path, rec.Code, rec.Body)
		}
		e.flags[flags.Chatbot] = false
		if rec := e.do(method, p, "u1", body(msg(2), "hi")); rec.Code != http.StatusForbidden ||
			!strings.Contains(rec.Body.String(), `"feature":"chatbot"`) {
			t.Error(path, rec.Code, rec.Body)
		}
		e.flags[flags.Chatbot] = true
	}
}

// dump is every value of every table, and the raw database files.
func (e *apiEnv) dump() string {
	e.t.Helper()
	ctx := context.Background()
	var out strings.Builder
	names := func() (list []string) {
		rows, err := e.db.Read.QueryContext(ctx, "SELECT name FROM sqlite_master WHERE type = 'table'")
		if err != nil {
			e.t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				e.t.Fatal(err)
			}
			list = append(list, n)
		}
		return list
	}()
	for _, table := range names {
		rows, err := e.db.Read.QueryContext(ctx, "SELECT * FROM "+table)
		if err != nil {
			e.t.Fatal(err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			values := make([]sql.RawBytes, len(cols))
			dest := make([]any, len(cols))
			for i := range values {
				dest[i] = &values[i]
			}
			if err := rows.Scan(dest...); err != nil {
				e.t.Fatal(err)
			}
			for _, v := range values {
				out.Write(v)
				out.WriteByte('\n')
			}
		}
		_ = rows.Close()
	}
	for _, suffix := range []string{"", "-wal"} {
		b, err := os.ReadFile(e.path + suffix)
		if err != nil {
			e.t.Fatal(err)
		}
		out.Write(b)
	}
	return out.String()
}

// The text of a question stays in the request: not in the log, not in the
// database (stored answers and events included).
func TestHandler_QuestionIsNeverLoggedOrStored(t *testing.T) {
	e := newAPI(t, 2, 1, "u1", "u2")
	const secret = "zzbimat"
	e.send("u1", msg(1), secret+" Pikachu hệ gì") // answered and charged
	e.send("u1", msg(2), secret+" pokemon abc")   // not understood
	e.send("u1", msg(3), "tiến hóa "+secret)      // asks which Pokémon
	e.send("u1", msg(1), secret+" resend")        // stored answer
	e.send("u1", msg(4), secret+" so sánh Pikachu và Raichu")
	e.send("u1", msg(5), secret+" Raichu hệ gì") // out of credit
	e.store.fail = true
	e.do(http.MethodPost, "/v1/chatbot", "u1", body(msg(6), secret+" pokemon yêu thích của tôi")) // error
	e.do(http.MethodPost, "/v1/chatbot", "u1", body("x", secret))                                 // refused
	e.do(http.MethodPost, "/v1/chatbot", "u1", `{"text":"`+secret)                                // broken JSON
	if e.count(replies) < 4 || e.count(asked, IntentInsufficientCredit) != 1 || !strings.Contains(e.logs.String(), "chatbot message failed") {
		t.Fatal("the cases did not run", e.count(replies), e.logs.String())
	}
	for what, content := range map[string]string{"log": e.logs.String(), "database": e.dump()} {
		if strings.Contains(strings.ToLower(content), secret) {
			t.Error("question found in the", what)
		}
	}
}
