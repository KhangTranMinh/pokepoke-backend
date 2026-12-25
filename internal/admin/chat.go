package admin

import (
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/chat"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// The Chat page shows the sentence patterns of the chatbot, how often each
// intent was answered, and tries a sentence with the same engine as the app
// without charging or storing anything (docs/api.md §17). The sentence travels
// in a POST body, never in a URL, so it is in no access log.

const chatPath = "/admin/chat"

// chatTried is what the engine made of one sentence.
type chatTried struct {
	Reply chat.Reply
	Cost  int64
}

type chatData struct {
	CSRF   string
	Text   string
	Error  string // of the form
	Tried  *chatTried
	Rules  []chat.Rule
	Counts []db.ChatIntentCount
	// Context continues the conversation with the next sentence.
	Context string
	MaxText int
}

func (h *Handler) renderChat(w http.ResponseWriter, r *http.Request, status int, d chatData) {
	d.CSRF, d.MaxText, d.Rules = h.sessionCSRF(r), chat.MaxTextRunes, h.cfg.Chat.Rules()
	var errs []string
	now := h.cfg.Clock.Now()
	var err error
	d.Counts, err = h.cfg.Source.ChatIntentCounts(r.Context(), now.Add(-24*time.Hour).UnixMilli(), now.Add(-7*24*time.Hour).UnixMilli())
	if err != nil {
		h.loadErr(r, "chat counts", err, &errs)
	}
	h.render(w, r, status, "chat", h.withErrors(h.page(r, "chat", d), errs))
}

func (h *Handler) chat(w http.ResponseWriter, r *http.Request) {
	h.renderChat(w, r, http.StatusOK, chatData{})
}

func (h *Handler) chatTry(w http.ResponseWriter, r *http.Request) {
	if !h.csrfForm(w, r) {
		return
	}
	d := chatData{Text: strings.TrimSpace(r.PostFormValue("text")), Context: r.PostFormValue("context")}
	if n := utf8.RuneCountInString(d.Text); n < 1 || n > chat.MaxTextRunes {
		d.Error = "Type a sentence of 1 to 200 characters."
		h.renderChat(w, r, http.StatusBadRequest, d)
		return
	}
	// No Favourites: there is no user here, so that question asks to sign in.
	reply, err := h.cfg.Chat.Answer(r.Context(), chat.Query{Text: d.Text, Context: d.Context})
	if err != nil {
		h.cfg.Log.ErrorContext(r.Context(), "admin: chat try failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		http.Error(w, "something failed (see the log page)", http.StatusInternalServerError)
		return
	}
	tried := &chatTried{Reply: reply}
	if reply.Chargeable {
		tried.Cost = h.cfg.ChatCost
	}
	d.Tried, d.Context = tried, reply.Context
	h.renderChat(w, r, http.StatusOK, d)
}
