package quiz

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
)

// tokenIsUser treats the bearer token as the user id.
type tokenIsUser struct{}

func (tokenIsUser) Authenticate(_ context.Context, token string) (auth.Principal, error) {
	if token == "" {
		return auth.Principal{}, auth.ErrUnauthorized
	}
	return auth.Principal{UserID: token}, nil
}

type flagState bool

func (f flagState) Enabled(_ context.Context, key string, s flags.Subject) bool {
	return bool(f) && key == flags.Quiz && s.UserID != ""
}

func (e *testEnv) do(on bool, method, path, user, body string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	NewHandler(e.svc, tokenIsUser{}, flagState(on), slog.New(slog.DiscardHandler)).Register(mux)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if user != "" {
		req.Header.Set("Authorization", "Bearer "+user)
	}
	req.Header.Set("X-Installation-Id", "11111111-1111-4111-8111-111111111111")
	req.Header.Set("X-Session-Id", "22222222-2222-4222-8222-222222222222")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) post(user string, quizID, optionID int64) *httptest.ResponseRecorder {
	return e.do(true, http.MethodPost, fmt.Sprintf("/v1/quizzes/%d/answer", quizID), user, fmt.Sprintf(`{"optionId":%d}`, optionID))
}

func keys(m map[string]any) []string { return slices.Sorted(maps.Keys(m)) }

func object(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err, rec.Body)
	}
	return m
}

// The field names are the contract of api.md §16, and nothing else may appear:
// the question must not tell the answer.
func TestHandler_QuestionDoesNotTellTheAnswer(t *testing.T) {
	e := newEnv(t, "u1")
	id, _, _ := e.quiz(t, 5) // charmeleon; no other id of the response is 5
	rec := e.do(true, http.MethodGet, "/v1/quizzes/random", "u1", "")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("ETag") != "" {
		t.Fatal(rec.Code, rec.Header(), rec.Body)
	}
	body := object(t, rec)
	if !slices.Equal(keys(body), []string{"daily", "emptyReason", "items"}) || body["emptyReason"] != nil {
		t.Fatal(rec.Body)
	}
	item := body["items"].([]any)[0].(map[string]any)
	if !slices.Equal(keys(item), []string{"attemptsLeft", "id", "imageUrl", "options", "wrongOptionIds"}) || item["id"] != float64(id) || item["attemptsLeft"] != float64(1) {
		t.Fatal(rec.Body)
	}
	if !regexp.MustCompile(`^https://x\.test/images/quiz/[0-9a-f]{16}\.png$`).MatchString(item["imageUrl"].(string)) {
		t.Fatal(item["imageUrl"])
	}
	for _, o := range item["options"].([]any) {
		if !slices.Equal(keys(o.(map[string]any)), []string{"id", "name"}) {
			t.Fatal(rec.Body)
		}
	}
	for _, leak := range []string{"correct", "pokemon", "artwork", "thumb", `"wrongOptionIds":null`} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Fatal(leak, " in ", rec.Body)
		}
	}
	if !strings.Contains(rec.Body.String(), `"daily":{"limit":10,"used":0,"resetsAt":"2026-12-28T17:00:00Z"}`) {
		t.Fatal(rec.Body)
	}
}

func TestHandler_AnswerJSON(t *testing.T) {
	e := newEnv(t, "u1")
	e.plan.retries = 1
	id, right, wrong := e.quiz(t, 1)
	rec := e.post("u1", id, wrong[0])
	want := `{"result":"wrong_retry","attemptsLeft":1,"correctOptionId":null,"pokemon":null,"creditEarned":0,"creditBalance":20,` +
		`"daily":{"limit":10,"used":1,"resetsAt":"2026-12-28T17:00:00Z"}}`
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != want {
		t.Fatal(rec.Code, got)
	}
	rec = e.post("u1", id, right)
	want = fmt.Sprintf(`{"result":"correct","attemptsLeft":0,"correctOptionId":%d,"pokemon":{"id":1,"name":"bulbasaur",`+
		`"imageUrl":"https://x.test/images/artwork/1.png","thumbnailUrl":"https://x.test/images/thumb/1.png","types":[]},`+
		`"creditEarned":5,"creditBalance":25,"daily":{"limit":10,"used":1,"resetsAt":"2026-12-28T17:00:00Z"}}`, right)
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != want {
		t.Fatal(rec.Code, got)
	}
	// The event carries the client of the request.
	if e.count(t, "SELECT COUNT(*) FROM events WHERE installation_id = '11111111-1111-4111-8111-111111111111' AND session_id = '22222222-2222-4222-8222-222222222222'") != 2 {
		t.Fatal("event without client")
	}
}

func TestHandler_Errors(t *testing.T) {
	e := newEnv(t, "u1")
	e.svc.cfg.DailyLimit = 1
	id, right, wrong := e.quiz(t, 1)
	id2, right2, _ := e.quiz(t, 2)
	answer := fmt.Sprintf("/v1/quizzes/%d/answer", id)
	check := func(name string, rec *httptest.ResponseRecorder, status int, want string) {
		t.Helper()
		if rec.Code != status || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	for _, m := range [][2]string{{http.MethodGet, "/v1/quizzes/random"}, {http.MethodPost, answer}} {
		check("no token", e.do(true, m[0], m[1], "", `{}`), 401, `"unauthorized"`)
		check("flag off", e.do(false, m[0], m[1], "u1", `{}`), 403, `"feature":"quiz"`)
	}
	for _, q := range []string{"limit=0", "limit=11", "limit=x"} {
		check(q, e.do(true, http.MethodGet, "/v1/quizzes/random?"+q, "u1", ""), 400, `"invalid_parameter"`)
	}
	check("limit=10", e.do(true, http.MethodGet, "/v1/quizzes/random?limit=10", "u1", ""), 200, `"items"`)
	check("bad id", e.do(true, http.MethodPost, "/v1/quizzes/x/answer", "u1", `{"optionId":1}`), 400, `"invalid_parameter"`)
	check("bad json", e.do(true, http.MethodPost, answer, "u1", `{`), 400, `"invalid_body"`)
	check("no option", e.do(true, http.MethodPost, answer, "u1", `{}`), 400, `"fields":["optionId"]`)
	check("foreign option", e.post("u1", id, right2), 400, `"invalid_parameter"`)
	check("unknown quiz", e.post("u1", 999, right), 404, `"not_found"`)
	check("deleted account", e.post("gone", id, right), 401, `"unauthorized"`)
	check("first", e.post("u1", id, right), 200, `"correct"`)
	check("other choice", e.post("u1", id, wrong[0]), 409, `"quiz_already_answered"`)
	check("daily limit", e.post("u1", id2, right2), 409, `"code":"quiz_daily_limit"`)
	check("resetsAt", e.post("u1", id2, right2), 409, `"resetsAt":"2026-12-28T17:00:00Z"`)
	_ = e.db.Close()
	check("closed database", e.do(true, http.MethodGet, "/v1/quizzes/random", "u1", ""), 500, `"internal_error"`)
	check("closed database", e.post("u1", id, right), 500, `"internal_error"`)
}
