package traffic

// Ghi lại mọi request đi qua, trừ các trang /admin.

import (
	"net/http"
	"strings"
)

// Middleware records every request except the dashboard's own. It must sit
// close to the router: the pattern is read from the request it passes on, so no
// middleware between the two may replace the request.
func (r *Recorder) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if p := req.URL.Path; p == adminPath || strings.HasPrefix(p, adminPath+"/") {
			next.ServeHTTP(w, req)
			return
		}
		start := r.clk.Now()
		sw := &statusWriter{ResponseWriter: w}
		returned := false
		defer func() {
			status := sw.status
			if status == 0 {
				status = http.StatusOK
				if !returned { // panic: the recover middleware answers 500
					status = http.StatusInternalServerError
				}
			}
			r.Record(routeOf(req), status, r.clk.Now().Sub(start))
		}()
		next.ServeHTTP(sw, req)
		returned = true
	})
}

// routeOf is the pattern the router matched; its catch-all "/" means none.
func routeOf(r *http.Request) string {
	if r.Pattern == "" || r.Pattern == "/" {
		return Unmatched
	}
	return r.Pattern
}

type statusWriter struct {
	http.ResponseWriter
	status int // 0 = nothing written
}

func (s *statusWriter) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(p []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(p)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }
