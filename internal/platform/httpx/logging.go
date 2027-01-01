package httpx

// Mỗi request một dòng log, không bao giờ có header, body hay mã bí mật.

import (
	"log/slog"
	"net/http"
	"strings"
	"time"
)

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
