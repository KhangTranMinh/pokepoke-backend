// Package chat shows the sentence patterns of the chatbot, how often each
// intent was answered, and tries a sentence with the same engine as the app
// without charging or storing anything (docs/api.md §17). The sentence travels
// in a POST body, never in a URL, so it is in no access log.
package chat

import (
	"context"
	"embed"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/ui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/ui/menu"
	bot "github.com/KhangTranMinh/pokepoke-backend/internal/feature/chat"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

//go:embed *.html
var files embed.FS

// Chat is the rule engine of the chatbot (implemented by *chat.Engine). The
// page only asks it: nothing is charged or stored.
type Chat interface {
	Answer(ctx context.Context, query bot.Query) (bot.Reply, error)
	Rules() []bot.Rule
}

// Source is the counts of answered intents.
type Source interface {
	ChatIntentCounts(ctx context.Context, daySince, weekSince int64) ([]db.ChatIntentCount, error)
}

// Deps is what the page needs.
type Deps struct {
	Chat   Chat
	Cost   int64
	Source Source
}

// Page is the Chat page.
type Page struct {
	*ui.Screen
	engine Chat
	cost   int64
	source Source
}

// New parses the templates of the page.
func New(site *ui.Site, d Deps) (*Page, error) {
	screen, err := site.Screen("chat", files, ui.Options{Columns: Columns()})
	if err != nil {
		return nil, err
	}
	return &Page{Screen: screen, engine: d.Chat, cost: d.Cost, source: d.Source}, nil
}

// Routes registers the routes of the page.
func (h *Page) Routes(handle ui.Handle) {
	handle("GET "+menu.PathChat, h.chat)
	handle("POST "+menu.PathChat, h.chatTry)
}

// chatTried is what the engine made of one sentence.
type chatTried struct {
	Reply bot.Reply
	Cost  int64
}

type chatData struct {
	CSRF   string
	Text   string
	Error  string // of the form
	Tried  *chatTried
	Rules  []bot.Rule
	Counts []db.ChatIntentCount
	// Context continues the conversation with the next sentence.
	Context string
	MaxText int
}

func (h *Page) renderChat(w http.ResponseWriter, r *http.Request, status int, d chatData) {
	d.CSRF, d.MaxText, d.Rules = h.SessionCSRF(r), bot.MaxTextRunes, h.engine.Rules()
	var errs []string
	now := h.Clock.Now()
	var err error
	d.Counts, err = h.source.ChatIntentCounts(r.Context(), now.Add(-24*time.Hour).UnixMilli(), now.Add(-7*24*time.Hour).UnixMilli())
	if err != nil {
		h.LoadErr(r, "chat counts", err, &errs)
	}
	h.Render(w, r, status, h.WithErrors(h.View(r, "chat", d), errs))
}

func (h *Page) chat(w http.ResponseWriter, r *http.Request) {
	h.renderChat(w, r, http.StatusOK, chatData{})
}

func (h *Page) chatTry(w http.ResponseWriter, r *http.Request) {
	if !h.CSRFForm(w, r) {
		return
	}
	d := chatData{Text: strings.TrimSpace(r.PostFormValue("text")), Context: r.PostFormValue("context")}
	if n := utf8.RuneCountInString(d.Text); n < 1 || n > bot.MaxTextRunes {
		d.Error = "Type a sentence of 1 to 200 characters."
		h.renderChat(w, r, http.StatusBadRequest, d)
		return
	}
	// No Favourites: there is no user here, so that question asks to sign in.
	reply, err := h.engine.Answer(r.Context(), bot.Query{Text: d.Text, Context: d.Context})
	if err != nil {
		h.Log.ErrorContext(r.Context(), "admin: chat try failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		http.Error(w, "something failed (see the log page)", http.StatusInternalServerError)
		return
	}
	tried := &chatTried{Reply: reply}
	if reply.Chargeable {
		tried.Cost = h.cost
	}
	d.Tried, d.Context = tried, reply.Context
	h.renderChat(w, r, http.StatusOK, d)
}
