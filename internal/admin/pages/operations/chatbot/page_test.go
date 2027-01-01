package chatbot_test

import (
	"database/sql"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/seed"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
)

func TestChatbot_ListsThePatternsAndCountsTheIntents(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	server.MustContain(t, e.Get(t, c, "/admin/operations/chatbot"), `href="/admin/operations/chatbot" class="active"`, "Sentence patterns", "greeting", "xin chao",
		"tiến hóa thành gì", "No messages in the last 7 days.")

	record := events.NewService(e.DB, e.Clk)
	if err := e.DB.InTx(t.Context(), func(tx *sql.Tx) error {
		for _, intent := range []string{"type_of", "type_of", "outOfScope"} {
			if err := record.Record(t.Context(), tx, events.Event{Name: events.ChatbotAsked, Properties: map[string]any{"intent": intent}}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	body := e.Get(t, c, "/admin/operations/chatbot")
	server.MustContain(t, body, "<tr><td>type_of</td><td>2</td><td>2</td></tr>", "<tr><td>outOfScope</td><td>1</td><td>1</td></tr>")
}

func TestChatbot_TryingASentenceChargesAndStoresNothing(t *testing.T) {
	e := server.NewEnv(t)
	seed.Catalog(t, e)
	if err := e.DB.SaveDetail(t.Context(), 4, `{"id":4,"name":"charmander","types":["fire"]}`, 2, `["fire"]`); err != nil {
		t.Fatal(err)
	}
	seed.Ash(t, e)
	c := e.Login(t)
	token := e.CSRF(t, c)
	try := func(form url.Values) (int, string) {
		form.Set("csrf", token)
		code, body, _ := e.Post(c, "/admin/operations/chatbot", form)
		return code, body
	}
	code, body := try(url.Values{"text": {"zzbimat Charmander hệ gì"}})
	if code != http.StatusOK {
		t.Fatal(code, body)
	}
	server.MustContain(t, body, "Intent <strong>type_of</strong> · costs 1 credit", "How it was understood", "zzbimat charmander he gi", `value="zzbimat Charmander hệ gì"`)
	// The next sentence continues the conversation.
	context := regexp.MustCompile(`name="context" value="([^"]+)"`).FindStringSubmatch(body)
	if context == nil {
		t.Fatal("no context", body)
	}
	_, body = try(url.Values{"text": {"còn chỉ số"}, "context": {context[1]}})
	server.MustContain(t, body, "<div><dt>Pokémon</dt><dd>charmander</dd></div>", "<div><dt>From the conversation</dt><dd>yes</dd></div>")

	for _, table := range []string{"events", "chatbot_replies", "credit_accounts", "credit_entries"} {
		var n int
		if err := e.DB.Read.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil || n != 0 {
			t.Fatal(table, n, err)
		}
	}
	if strings.Contains(e.Stdout.String(), "zzbimat") {
		t.Error("the sentence is in the log")
	}
}

func TestChatbot_BadFormsAndAccess(t *testing.T) {
	e := server.NewEnv(t)
	if rec := e.Do(http.MethodPost, "/admin/operations/chatbot", url.Values{"text": {"hi"}}); rec.Code != http.StatusSeeOther {
		t.Error("without login:", rec.Code)
	}
	c := e.Login(t)
	if code, _, _ := e.Post(c, "/admin/operations/chatbot", url.Values{"text": {"hi"}}); code != http.StatusForbidden {
		t.Error("without CSRF:", code)
	}
	token := e.CSRF(t, c)
	for _, text := range []string{" ", strings.Repeat("a", 201)} {
		code, body, _ := e.Post(c, "/admin/operations/chatbot", url.Values{"csrf": {token}, "text": {text}})
		if code != http.StatusBadRequest || !strings.Contains(body, "Type a sentence of 1 to 200 characters.") {
			t.Error(len(text), code)
		}
	}
	// A GET with a sentence in the URL tries nothing.
	if body := e.Get(t, c, "/admin/operations/chatbot?text=Pikachu"); strings.Contains(body, "How it was understood") {
		t.Error("GET ran the engine")
	}
}
