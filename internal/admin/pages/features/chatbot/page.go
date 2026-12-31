// Package chatbot shows the sentence patterns of the chatbot, how often each
// intent was answered, and tries a sentence with the same engine as the app
// without charging or storing anything (docs/api.md §17). The sentence travels
// in a POST body, never in a URL, so it is in no access log.
package chatbot

import (
	"context"
	"embed"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	bot "github.com/KhangTranMinh/pokepoke-backend/internal/feature/chatbot"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

//go:embed *.html
var files embed.FS

// Chatbot is the rule engine of the chatbot (implemented by *chatbot.Engine). The
// page only asks it: nothing is charged or stored.
type Chatbot interface {
	Answer(ctx context.Context, query bot.Query) (bot.Reply, error)
	Rules() []bot.Rule
}

// Source is the counts of answered intents.
type Source interface {
	ChatbotIntentCounts(ctx context.Context, daySince, weekSince int64) ([]db.ChatbotIntentCount, error)
}

// Deps is what the page needs.
type Deps struct {
	Chatbot Chatbot
	Cost    int64
	Source  Source
}

// Page is the Chatbot page.
type Page struct {
	*sharedui.Screen
	engine Chatbot
	cost   int64
	source Source
}

// NewPage parses the templates of the page.
func NewPage(site *sharedui.Site, d Deps) (*Page, error) {
	screen, err := site.Screen("chatbot", files, sharedui.Options{Columns: Columns()})
	if err != nil {
		return nil, err
	}
	return &Page{Screen: screen, engine: d.Chatbot, cost: d.Cost, source: d.Source}, nil
}

// Routes registers the routes of the page.
func (h *Page) Routes(handle sharedui.Handle) {
	handle("GET "+menu.PathChatbot, h.getPage)
	handle("POST "+menu.PathChatbot, h.postTry)
}

// chatbotTried is what the engine made of one sentence.
type chatbotTried struct {
	Reply bot.Reply
	Cost  int64
}

type chatbotData struct {
	CSRF   string
	Text   string
	Error  string // of the form
	Tried  *chatbotTried
	Rules  []bot.Rule
	Counts []db.ChatbotIntentCount
	// Context continues the conversation with the next sentence.
	Context string
	MaxText int
}

func (h *Page) renderChatbot(w http.ResponseWriter, r *http.Request, status int, d chatbotData) {
	d.CSRF, d.MaxText, d.Rules = h.SessionCSRF(r), bot.MaxTextRunes, h.engine.Rules()
	var errs []string
	now := h.Clock.Now()
	var err error
	d.Counts, err = h.source.ChatbotIntentCounts(r.Context(), now.Add(-24*time.Hour).UnixMilli(), now.Add(-7*24*time.Hour).UnixMilli())
	if err != nil {
		h.LoadErr(r, "chatbot counts", err, &errs)
	}
	h.Render(w, r, status, h.WithErrors(h.View(r, "chatbot", d), errs))
}

func (h *Page) getPage(w http.ResponseWriter, r *http.Request) {
	h.renderChatbot(w, r, http.StatusOK, chatbotData{})
}

func (h *Page) postTry(w http.ResponseWriter, r *http.Request) {
	if !h.CSRFForm(w, r) {
		return
	}
	d := chatbotData{Text: strings.TrimSpace(r.PostFormValue("text")), Context: r.PostFormValue("context")}
	if n := utf8.RuneCountInString(d.Text); n < 1 || n > bot.MaxTextRunes {
		d.Error = "Type a sentence of 1 to 200 characters."
		h.renderChatbot(w, r, http.StatusBadRequest, d)
		return
	}
	// No Favourites: there is no user here, so that question asks to sign in.
	reply, err := h.engine.Answer(r.Context(), bot.Query{Text: d.Text, Context: d.Context})
	if err != nil {
		h.Log.ErrorContext(r.Context(), "admin: chatbot try failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		http.Error(w, "something failed (see the log page)", http.StatusInternalServerError)
		return
	}
	tried := &chatbotTried{Reply: reply}
	if reply.Chargeable {
		tried.Cost = h.cost
	}
	d.Tried, d.Context = tried, reply.Context
	h.renderChatbot(w, r, http.StatusOK, d)
}
