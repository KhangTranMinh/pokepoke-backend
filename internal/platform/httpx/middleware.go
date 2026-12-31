package httpx

// Các middleware chung. Hình dạng luôn là: nhận handler `next`, trả handler mới bọc ngoài.
// Code TRƯỚC next.ServeHTTP chạy lúc request đi vào, code SAU nó chạy lúc response đi ra
// (giống trước / sau chain.proceed(request) trong OkHttp Interceptor).

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"
)

// MaxBodyBytes is the request body limit (docs/design.md §2: 16 KB).
const MaxBodyBytes = 16 << 10

// HeaderRequestID is the request id header set on every response.
const HeaderRequestID = "X-Request-Id"

type ctxKey int

const requestIDKey ctxKey = iota

// RequestIDFrom returns the request id stored in ctx, or "".
func RequestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey).(string)
	return id
}

// RequestID generates a fresh id per request (a client supplied one is never
// trusted), stores it in the context and sets X-Request-Id on the response.
//
// Khi app báo lỗi, lấy X-Request-Id trong response rồi tìm đúng id đó ở /admin/logs để thấy log của request ấy.
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := newRequestID()
		w.Header().Set(HeaderRequestID, id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey, id)))
	})
}

func newRequestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand does not fail on supported platforms; an id is still needed.
		return "unknown"
	}
	return hex.EncodeToString(b[:])
}

// http.ResponseWriter chỉ cho ghi, không cho đọc lại status. Bọc nó để Logging biết đã trả mã nào.
// Khai báo kiểu không tên trường là "embedding": gần giống `class X(w: Writer) : Writer by w` của Kotlin.
type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if !s.wrote {
		s.status, s.wrote = code, true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(p []byte) (int, error) {
	if !s.wrote {
		s.status, s.wrote = http.StatusOK, true
	}
	return s.ResponseWriter.Write(p)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// quietPath is the operator dashboard: it refreshes itself, so its successful
// requests would push real log lines out of the in-memory buffer (design.md §8b).
const quietPath = "/admin"

// quietRequest reports whether a finished request is left out of the log.
func quietRequest(path string, status int) bool {
	return status < http.StatusBadRequest && (path == quietPath || strings.HasPrefix(path, quietPath+"/"))
}

// secretSegment is the path prefix followed by a secret: the code of a payment
// page link (docs/api.md §19.5), which alone allows paying that payment.
const secretSegment = "/pay/"

// LogPath is path as it may be written to a log: whatever follows /pay/ is
// masked, however the path was written (//pay/x, /a/../pay/x, /PAY/x).
func LogPath(path string) string {
	if i := strings.Index(strings.ToLower(path), secretSegment); i >= 0 {
		return path[:i] + secretSegment + "***"
	}
	return path
}

// Logging logs one JSON line per request. It deliberately logs only method,
// path (no query string, through LogPath), status and duration: never headers or bodies.
// Successful (< 400) requests under /admin are not logged.
func Logging(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(rec, r)
			if quietRequest(r.URL.Path, rec.status) {
				return
			}
			logger.LogAttrs(r.Context(), slog.LevelInfo, "request",
				slog.String("requestId", RequestIDFrom(r.Context())),
				slog.String("method", r.Method),
				slog.String("path", LogPath(r.URL.Path)),
				slog.Int("status", rec.status),
				slog.Int64("durationMs", time.Since(start).Milliseconds()),
			)
		})
	}
}

// Recover turns a handler panic into 500 internal_error without leaking
// details to the client; the panic value and stack go to the log only.
//
// panic giống exception không ai bắt. Không có lớp này, client chỉ thấy kết nối bị ngắt;
// có nó thì client nhận 500 đúng định dạng JSON, chi tiết chỉ nằm trong log.
func Recover(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				rec := recover()
				if rec == nil {
					return
				}
				if rec == http.ErrAbortHandler { //nolint:errorlint // sentinel panic value, not an error chain
					panic(rec)
				}
				logger.LogAttrs(r.Context(), slog.LevelError, "panic recovered",
					slog.String("requestId", RequestIDFrom(r.Context())),
					slog.Any("panic", rec),
					slog.String("stack", string(debug.Stack())),
				)
				WriteError(w, r, http.StatusInternalServerError, CodeInternalError, "Internal server error")
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// BodyLimit caps request bodies at limit bytes. A declared Content-Length over
// the limit is rejected up front with 413; otherwise reads past the limit fail
// with *http.MaxBytesError, which DecodeJSON maps to 413.
func BodyLimit(limit int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.ContentLength > limit {
				WriteError(w, r, http.StatusRequestEntityTooLarge, CodePayloadTooLarge, "Request body is too large")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
			next.ServeHTTP(w, r)
		})
	}
}

// Chain applies middleware so that the first one is the outermost.
func Chain(h http.Handler, mw ...func(http.Handler) http.Handler) http.Handler {
	// Bọc từ trong ra ngoài, nên phần tử đầu danh sách là lớp ngoài cùng.
	for i := len(mw) - 1; i >= 0; i-- {
		h = mw[i](h)
	}
	return h
}
