package appconfig

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// Request headers the apps send with every request.
const (
	HeaderPlatform = "X-App-Platform"
	HeaderVersion  = "X-App-Version"
)

// Paths outdated apps still reach: the config tells them where to update, and
// heartbeats keep the dashboard counting the builds that are still out there.
const (
	configPath    = "/v1/app-config"
	heartbeatPath = "/v1/heartbeat"
)

// Rules gives the version rules in effect (implemented by *Service).
type Rules interface {
	Policy() Policy
}

// Handler serves the app version gate.
type Handler struct {
	rules Rules
	log   *slog.Logger
}

// NewHandler returns a handler reading rules on every request.
func NewHandler(rules Rules, log *slog.Logger) *Handler {
	return &Handler{rules: rules, log: log}
}

// Register adds GET /v1/app-config to mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+configPath, h.get)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	info, ok := h.rules.Policy().Info(r.URL.Query().Get("platform"))
	if !ok {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeInvalidParameter, "platform must be android or ios")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	httpx.WriteJSON(w, http.StatusOK, info)
}

// exempt reports the paths the gate never blocks: health checks, the operator
// dashboard, the images, the heartbeat and the config endpoint itself.
func exempt(path string) bool {
	return path == configPath || path == heartbeatPath || path == "/admin" ||
		strings.HasPrefix(path, "/admin/") ||
		strings.HasPrefix(path, "/health/") ||
		strings.HasPrefix(path, "/images/")
}

// Middleware answers 426 update_required to a request whose app headers name a
// version below the minimum. Requests without (or with unreadable) headers pass:
// builds released before the headers existed must keep working.
//
// App gửi X-App-Platform + X-App-Version ở mọi request (gắn một chỗ bằng interceptor). Bản quá cũ nhận 426
// thì hiện màn "Vui lòng cập nhật". Bản không gửi header vẫn được đi qua.
func (h *Handler) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		platform, version := r.Header.Get(HeaderPlatform), r.Header.Get(HeaderVersion)
		if exempt(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		policy := h.rules.Policy() // one snapshot: the answer matches the check
		if !policy.Outdated(platform, version) {
			next.ServeHTTP(w, r)
			return
		}
		info, _ := policy.Info(platform) // Outdated implies a known platform
		h.log.LogAttrs(r.Context(), slog.LevelInfo, "app update required",
			slog.String("requestId", httpx.RequestIDFrom(r.Context())),
			slog.String("platform", platform),
			slog.String("appVersion", version),
			slog.String("minVersion", info.MinVersion),
			slog.String("path", httpx.LogPath(r.URL.Path)),
		)
		detail := httpx.ErrorDetail{Code: httpx.CodeUpdateRequired, Message: "This app version is no longer supported", MinVersion: info.MinVersion}
		if info.UpdateURL != nil {
			detail.UpdateURL = *info.UpdateURL
		}
		w.Header().Set("Cache-Control", "no-store")
		httpx.WriteErrorDetail(w, r, http.StatusUpgradeRequired, detail)
	})
}
