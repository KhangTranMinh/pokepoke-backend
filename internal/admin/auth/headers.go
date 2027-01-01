package auth

// Header bảo mật của mọi trang.

import (
	"net/http"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// Secured adds the security headers and the same-origin check for POST.
//
// Các header này ra lệnh cho trình duyệt: không cache, không cho nhúng vào iframe, chỉ nạp tài nguyên cùng trang.
func (g *Guard) Secured(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Cache-Control", "no-store")
		hd.Set("X-Frame-Options", "DENY")
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Content-Security-Policy", sharedui.ContentPolicy)
		hd.Set("Referrer-Policy", "same-origin")
		if r.Method == http.MethodPost && !g.sameOrigin(r) {
			g.cfg.Log.WarnContext(r.Context(), "admin: cross-origin POST rejected", "requestId", httpx.RequestIDFrom(r.Context()), "path", r.URL.Path)
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}
