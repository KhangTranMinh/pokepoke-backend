package httpx

import (
	"net/http"
)

// MaxBodyBytes is the request body limit (docs/design.md §2: 16 KB).
const MaxBodyBytes = 16 << 10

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
