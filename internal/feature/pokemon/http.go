package pokemon

// Tầng HTTP. Mỗi handler luôn theo ba bước: đọc và kiểm tham số -> gọi service -> đổi kết quả / lỗi thành response.
// Không có nghiệp vụ ở đây.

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

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// List parameter bounds (api.md §3.1).
const (
	defaultLimit = 20
	maxLimit     = 100
	// cacheControl for /v1/pokemon* (design.md §9).
	cacheControl = "public, max-age=300"
)

// Lister is what the handler needs from the service.
//
// Handler chỉ biết interface này, không biết *Service cụ thể, để test handler riêng.
type Lister interface {
	List(ctx context.Context, offset, limit int) (ListPage, error)
	Detail(ctx context.Context, id int64) (DetailResult, error)
	Search(ctx context.Context, q string, limit int) (SearchResult, error)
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
	mux.HandleFunc("GET /v1/pokemon/search", h.search) // literal beats {id}
	mux.HandleFunc("GET /v1/pokemon/{id}", h.detail)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	offset, limit, msg := parseListParams(r)
	if msg != "" {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeInvalidParameter, msg)
		return
	}
	// errors.Is so lỗi theo giá trị, tương tự `catch (e: NotReadyException)`. Lỗi đã biết -> mã riêng cho app;
	// còn lại -> 500 chung chung, chi tiết chỉ ghi log.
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
	h.writeCached(w, r, page)
}

func (h *Handler) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := defaultSearchLimit
	if q.Has("limit") {
		n, err := strconv.Atoi(q.Get("limit"))
		if err != nil || n < 1 || n > maxSearchLimit {
			httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeInvalidParameter, "limit must be an integer between 1 and 50")
			return
		}
		limit = n
	}
	res, err := h.svc.Search(r.Context(), q.Get("q"), limit)
	switch {
	case errors.Is(err, ErrInvalidQuery):
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeInvalidParameter, "q must be 1 to 50 characters of letters, digits or '-'")
		return
	case errors.Is(err, ErrNotReady):
		httpx.WriteError(w, r, http.StatusServiceUnavailable, httpx.CodeNotReady, "Catalog is not ready yet")
		return
	case err != nil:
		h.log.ErrorContext(r.Context(), "search failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternalError, "Internal server error")
		return
	}
	h.writeCached(w, r, res)
}

func (h *Handler) detail(w http.ResponseWriter, r *http.Request) {
	raw := r.PathValue("id")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id < 1 || raw[0] == '+' {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeInvalidParameter, "id must be a positive integer")
		return
	}
	view, err := h.svc.Detail(r.Context(), id)
	rid := httpx.RequestIDFrom(r.Context())
	switch {
	case errors.Is(err, ErrNotReady):
		httpx.WriteError(w, r, http.StatusServiceUnavailable, httpx.CodeNotReady, "Catalog is not ready yet")
		return
	case errors.Is(err, ErrPokemonNotFound):
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodePokemonNotFound, "Pokemon not found")
		return
	case errors.Is(err, ErrUpstream):
		h.log.WarnContext(r.Context(), "pokemon detail: upstream unavailable", "requestId", rid, "pokemonId", id, "error", err)
		httpx.WriteError(w, r, http.StatusBadGateway, httpx.CodeUpstreamUnavailable, "Pokemon data is temporarily unavailable")
		return
	case r.Context().Err() != nil:
		return // client went away
	case err != nil:
		h.log.ErrorContext(r.Context(), "pokemon detail failed", "requestId", rid, "pokemonId", id, "error", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternalError, "Internal server error")
		return
	}
	h.writeCached(w, r, view)
}

// writeCached sends v as JSON with Cache-Control and an ETag that is a hash of
// the exact body (changes whenever anything in the body changes and never
// otherwise); a matching If-None-Match gets 304.
//
// ETag = "dấu vân tay" của nội dung. OkHttp có bật Cache sẽ tự gửi lại nó trong If-None-Match; nội dung chưa đổi
// thì server trả 304 không kèm body, tiết kiệm băng thông. max-age=300: trong 5 phút không cần hỏi lại server.
func (h *Handler) writeCached(w http.ResponseWriter, r *http.Request, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		h.log.ErrorContext(r.Context(), "encode response failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternalError, "Internal server error")
		return
	}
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
		h.log.WarnContext(r.Context(), "write response failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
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
