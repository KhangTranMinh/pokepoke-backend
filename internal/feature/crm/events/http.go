package events

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

const eventsPath = "/v1/events"

// Handler serves POST /v1/events.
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

// Register adds POST /v1/events to mux. The token is checked first (a bad one is
// 401 and nothing is written), then the flag for that caller.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST "+eventsPath, auth.Optional(h.auth, h.log, flags.Require(h.flags, flags.EventTracking, h.post)))
}

type eventBody struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	SessionID  string          `json:"sessionId"`
	Seq        int64           `json:"seq"`
	OccurredAt string          `json:"occurredAt"`
	Properties json.RawMessage `json:"properties"`
}

// parse checks the envelope of one event; the second result names the first
// wrong field. A wrong envelope is a client bug and fails the whole request.
func (e eventBody) parse() (Incoming, string) {
	id, ok := httpx.ParseUUID(e.ID)
	if !ok {
		return Incoming{}, "id"
	}
	session, ok := httpx.ParseUUID(e.SessionID)
	if !ok {
		return Incoming{}, "sessionId"
	}
	if e.Name == "" {
		return Incoming{}, "name"
	}
	if e.Seq < 1 {
		return Incoming{}, "seq"
	}
	at, err := time.Parse(time.RFC3339, e.OccurredAt)
	if err != nil {
		return Incoming{}, "occurredAt"
	}
	return Incoming{ID: id, SentID: e.ID, Name: e.Name, SessionID: session, Seq: e.Seq, OccurredAt: at, Properties: e.Properties}, ""
}

func invalidBody(w http.ResponseWriter, r *http.Request, message, field string) {
	httpx.WriteErrorDetail(w, r, http.StatusBadRequest, httpx.ErrorDetail{Code: httpx.CodeInvalidBody, Message: message, Fields: []string{field}})
}

func (h *Handler) post(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	installation := httpx.InstallationID(r)
	if installation == "" {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeInvalidParameter, httpx.HeaderInstallationID+" must be a UUID")
		return
	}
	var body struct {
		Events []eventBody `json:"events"`
	}
	if !httpx.DecodeJSON(w, r, &body) {
		return
	}
	if len(body.Events) < 1 || len(body.Events) > MaxBatch {
		invalidBody(w, r, fmt.Sprintf("events must hold 1 to %d events", MaxBatch), "events")
		return
	}
	batch := make([]Incoming, len(body.Events))
	for i, e := range body.Events {
		in, wrong := e.parse()
		if wrong != "" {
			invalidBody(w, r, "An event is missing a field or has a wrong one", fmt.Sprintf("events[%d].%s", i, wrong))
			return
		}
		batch[i] = in
	}
	p, _ := auth.PrincipalFrom(r.Context())
	res, err := h.svc.Ingest(r.Context(), p.UserID, installation, batch)
	switch {
	case errors.Is(err, ErrUnknownUser):
		auth.Unauthorized(w, r)
	case err != nil:
		h.log.ErrorContext(r.Context(), "store events failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternalError, "Internal server error")
	default:
		httpx.WriteJSON(w, http.StatusOK, res)
	}
}
