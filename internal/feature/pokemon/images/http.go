package images

// Chỉ dùng khi chạy local (SERVE_IMAGES=true). Trên VPS, /images/* do Caddy trả thẳng từ đĩa.

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
)

var servable = regexp.MustCompile(`^(placeholder\.png|(artwork|thumb)/[0-9]+\.png|(quiz|cards)/[0-9a-f]{16}\.png)$`)

// Handler serves the image directory (SERVE_IMAGES=true, local development;
// on the VPS Caddy serves /images directly). Only the known file shapes
// are served: no directory listing, no path traversal.
func Handler(dir string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("path")
		if !servable.MatchString(name) {
			http.NotFound(w, r)
			return
		}
		file := filepath.Join(dir, filepath.FromSlash(name))
		st, err := os.Stat(file) //nolint:gosec // name is validated by the servable regexp (no traversal)
		if err != nil || !st.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		// Image content at a URL never changes (design.md §5.3).
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		http.ServeFile(w, r, file) //nolint:gosec // name is validated by the servable regexp (no traversal)
	})
}

// Register adds GET /images/{path...} to mux.
func Register(mux *http.ServeMux, dir string) {
	mux.Handle("GET /images/{path...}", Handler(dir))
}
