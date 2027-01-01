package httpx

import (
	"log/slog"
	"net/http"
	"runtime/debug"
)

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
