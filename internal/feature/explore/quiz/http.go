package quiz

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/text"
)

// Handler serves /v1/quizzes/*.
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

// Register adds the routes to mux: a bearer token first, then the quiz flag for
// that user.
func (h *Handler) Register(mux *http.ServeMux) {
	guard := func(f http.HandlerFunc) http.HandlerFunc {
		return auth.Require(h.auth, h.log, flags.Require(h.flags, flags.Quiz, f))
	}
	mux.HandleFunc("GET /v1/quizzes/random", guard(h.random))
	mux.HandleFunc("POST /v1/quizzes/{id}/answer", guard(h.answer))
}

func invalidParameter(w http.ResponseWriter, r *http.Request, message string) {
	httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeInvalidParameter, message)
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	var limit *DailyLimitError
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "Quiz not found")
	case errors.Is(err, ErrUnknownOption):
		invalidParameter(w, r, "optionId is not an option of this quiz")
	case errors.Is(err, ErrAlreadyAnswered):
		httpx.WriteError(w, r, http.StatusConflict, httpx.CodeQuizAlreadyAnswered, "This quiz is already answered")
	case errors.As(err, &limit):
		httpx.WriteErrorDetail(w, r, http.StatusConflict, httpx.ErrorDetail{
			Code: httpx.CodeQuizDailyLimit, Message: "No more quizzes today", ResetsAt: text.ISOTime(limit.ResetsAt),
		})
	case errors.Is(err, credit.ErrUnknownUser): // deleted while the access token was still valid
		auth.Unauthorized(w, r)
	default:
		h.log.ErrorContext(r.Context(), what+" failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternalError, "Internal server error")
	}
}

func (h *Handler) random(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	limit := MaxList
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > MaxList {
			invalidParameter(w, r, "limit must be from 1 to 10")
			return
		}
		limit = n
	}
	p, _ := auth.PrincipalFrom(r.Context())
	list, err := h.svc.Random(r.Context(), p.UserID, limit)
	if err != nil {
		h.fail(w, r, "list quizzes", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, list)
}

func (h *Handler) answer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		invalidParameter(w, r, "quiz id must be a positive number")
		return
	}
	var body struct {
		OptionID *int64 `json:"optionId"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	if body.OptionID == nil {
		httpx.WriteErrorDetail(w, r, http.StatusBadRequest, httpx.ErrorDetail{
			Code: httpx.CodeInvalidBody, Message: "optionId is required", Fields: []string{"optionId"},
		})
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	ctx := httpx.WithClient(r.Context(), httpx.ClientOf(r))
	out, err := h.svc.Answer(ctx, p.UserID, id, *body.OptionID)
	if err != nil {
		h.fail(w, r, "answer quiz", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
