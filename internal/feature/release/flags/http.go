package flags

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

const featuresPath = "/v1/features"

// SubjectFrom describes the caller of r. The user is the Principal set by
// auth.Require / auth.Optional, so run one of them first.
func SubjectFrom(r *http.Request) Subject {
	p, _ := auth.PrincipalFrom(r.Context())
	return Subject{
		UserID:         p.UserID,
		InstallationID: httpx.InstallationID(r),
		Platform:       r.Header.Get(appconfig.HeaderPlatform),
		Version:        r.Header.Get(appconfig.HeaderVersion),
	}
}

// Checker evaluates one flag (implemented by *Service).
type Checker interface {
	Enabled(ctx context.Context, key string, subject Subject) bool
}

// Require wraps next so it only runs when the feature key is on for the caller;
// otherwise it answers 403 feature_disabled. Put it inside auth.Require, so the
// flag is evaluated for the user:
//
//	auth.Require(a, log, flags.Require(svc, flags.Quiz, h.random))
func Require(c Checker, key string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !c.Enabled(r.Context(), key, SubjectFrom(r)) {
			w.Header().Set("Cache-Control", "no-store")
			httpx.WriteErrorDetail(w, r, http.StatusForbidden, httpx.ErrorDetail{
				Code: httpx.CodeFeatureDisabled, Message: "This feature is not available", Feature: key,
			})
			return
		}
		next(w, r)
	}
}

// Handler serves GET /v1/features.
type Handler struct {
	svc  *Service
	auth auth.Authenticator
	log  *slog.Logger
}

// NewHandler builds the handler.
func NewHandler(svc *Service, a auth.Authenticator, log *slog.Logger) *Handler {
	return &Handler{svc: svc, auth: a, log: log}
}

// Register adds GET /v1/features to mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+featuresPath, auth.Optional(h.auth, h.log, h.get))
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"features": h.svc.All(r.Context(), SubjectFrom(r))})
}
