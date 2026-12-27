package chatbot

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// Handler serves /v1/chatbot*.
type Handler struct {
	svc   *Service
	auth  auth.Authenticator
	flags flags.Checker
	log   *slog.Logger
}

// NewHandler builds the handler.
func NewHandler(svc *Service, a auth.Authenticator, f flags.Checker, log *slog.Logger) *Handler {
	return &Handler{svc: svc, auth: a, flags: f, log: log}
}

// Register adds the routes to mux: a bearer token first, then the chatbot flag
// for that user.
func (h *Handler) Register(mux *http.ServeMux) {
	guard := func(f http.HandlerFunc) http.HandlerFunc {
		return auth.Require(h.auth, h.log, flags.Require(h.flags, flags.Chatbot, f))
	}
	mux.HandleFunc("GET /v1/chatbot/intro", guard(h.intro))
	mux.HandleFunc("POST /v1/chatbot", guard(h.send))
}

// fail must never put anything of the request body into the log.
func (h *Handler) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	if errors.Is(err, credit.ErrUnknownUser) { // deleted while the access token was still valid
		auth.Unauthorized(w, r)
		return
	}
	h.log.ErrorContext(r.Context(), what+" failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternalError, "Internal server error")
}

func (h *Handler) intro(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, _ := auth.PrincipalFrom(r.Context())
	intro, err := h.svc.Intro(r.Context(), p.UserID)
	if err != nil {
		h.fail(w, r, "chatbot intro", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, intro)
}

// actions lists the buttons whose feature is on for the caller.
func (h *Handler) actions(r *http.Request) []string {
	subject := flags.SubjectFrom(r)
	out := []string{}
	for _, a := range []struct{ action, flag string }{{ActionOpenQuiz, flags.Quiz}, {ActionOpenTopup, flags.Topup}} {
		if h.flags.Enabled(r.Context(), a.flag, subject) {
			out = append(out, a.action)
		}
	}
	return out
}

func (h *Handler) send(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var body struct {
		MessageID string `json:"messageId"`
		Text      string `json:"text"`
		// Raw: a context of the wrong type is ignored like any broken one.
		Context json.RawMessage `json:"context"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	id, ok := httpx.ParseUUID(body.MessageID)
	text := strings.TrimSpace(body.Text)
	var fields []string
	if !ok {
		fields = append(fields, "messageId")
	}
	if n := utf8.RuneCountInString(text); n < 1 || n > MaxTextRunes {
		fields = append(fields, "text")
	}
	if len(fields) > 0 {
		httpx.WriteErrorDetail(w, r, http.StatusBadRequest, httpx.ErrorDetail{
			Code: httpx.CodeInvalidBody, Message: "messageId must be a UUID and text 1 to 200 characters", Fields: fields,
		})
		return
	}
	var chatbotCtx string
	if json.Unmarshal(body.Context, &chatbotCtx) != nil {
		chatbotCtx = ""
	}
	p, _ := auth.PrincipalFrom(r.Context())
	ctx := httpx.WithClient(r.Context(), httpx.ClientOf(r))
	out, err := h.svc.Send(ctx, Message{UserID: p.UserID, MessageID: id, Text: text, Context: chatbotCtx, Actions: h.actions(r)})
	if err != nil {
		h.fail(w, r, "chatbot message", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
