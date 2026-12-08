package pokemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/httpx"
)

// List parameter bounds (api.md §3.1).
const (
	defaultLimit = 20
	maxLimit     = 100
	// cacheControl for /v1/pokemon* (plan.md §9).
	cacheControl = "public, max-age=300"
)

// Lister is what the handler needs from the service.
type Lister interface {
	List(ctx context.Context, offset, limit int) (Page, error)
}

// Handler serves the pokemon endpoints.
type Handler struct {
	svc Lister
	log *slog.Logger
}

// NewHandler builds the handler.
func NewHandler(svc Lister, log *slog.Logger) *Handler { return &Handler{svc: svc, log: log} }

// Register adds the routes to mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/pokemon", h.list)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	offset, limit, msg := parseListParams(r)
	if msg != "" {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeInvalidParameter, msg)
		return
	}
	page, err := h.svc.List(r.Context(), offset, limit)
	switch {
	case errors.Is(err, ErrNotReady):
		httpx.WriteError(w, r, http.StatusServiceUnavailable, httpx.CodeNotReady, "Catalog is not ready yet")
		return
	case err != nil:
		h.log.ErrorContext(r.Context(), "list pokemon failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternalError, "Internal server error")
		return
	}
	body, err := json.Marshal(page)
	if err != nil {
		h.log.ErrorContext(r.Context(), "encode pokemon page failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternalError, "Internal server error")
		return
	}
	// The ETag is a hash of the exact body, so it changes whenever anything in
	// the page changes (sync, types, image URLs) and never otherwise.
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	hd := w.Header()
	hd.Set("Cache-Control", cacheControl)
	hd.Set("ETag", etag)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	hd.Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(append(body, '\n')); err != nil {
		h.log.WarnContext(r.Context(), "write pokemon page failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	}
}

// parseListParams validates offset / limit; msg is non-empty when invalid.
func parseListParams(r *http.Request) (offset, limit int, msg string) {
	q := r.URL.Query()
	limit = defaultLimit
	if v := q.Get("offset"); v != "" || q.Has("offset") {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return 0, 0, "offset must be an integer >= 0"
		}
		offset = n
	}
	if v := q.Get("limit"); v != "" || q.Has("limit") {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxLimit {
			return 0, 0, "limit must be an integer between 1 and 100"
		}
		limit = n
	}
	return offset, limit, ""
}

// etagMatches implements If-None-Match weak comparison (RFC 9110 §13.1.2).
func etagMatches(header, etag string) bool {
	for _, c := range strings.Split(header, ",") {
		c = strings.TrimSpace(c)
		if c == "*" || strings.TrimPrefix(c, "W/") == etag {
			return true
		}
	}
	return false
}
