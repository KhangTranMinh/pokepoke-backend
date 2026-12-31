// Package heartbeat implements the client heartbeat (docs/api.md §11,
// docs/design.md §8b): apps report "I am active" so the dashboard can count
// installations by platform / flavor / version. Authentication is optional:
// a valid access token attaches the user, anything else is anonymous.
package heartbeat

// App gọi POST /v1/heartbeat để báo "bản cài này còn hoạt động"; dashboard đếm số thiết bị theo phiên bản.
// Một kiểu analytics tối giản, tự làm.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// Retention is how long an installation may stay silent before it is deleted.
const Retention = 90 * 24 * time.Hour

const (
	maxVersionLen = 32
	maxModelLen   = 64
)

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Store is the persistence the service needs (implemented by *db.DB).
type Store interface {
	UpsertInstallation(ctx context.Context, in db.Installation, nowMillis int64) error
	DeleteInstallationsSeenBefore(ctx context.Context, cutoff int64) (int64, error)
}

// Report is the decoded request body. Pointers tell "missing" from zero values.
type Report struct {
	InstallationID *string `json:"installationId"`
	Platform       *string `json:"platform"`
	Flavor         *string `json:"flavor"`
	AppVersion     *string `json:"appVersion"`
	BuildNumber    *int64  `json:"buildNumber"`
	OSVersion      *string `json:"osVersion"`
	DeviceModel    *string `json:"deviceModel"`
	Locale         *string `json:"locale"`
	PushEnabled    *bool   `json:"pushEnabled"`
}

// Validate checks the report against api.md §11.1. It returns the installation
// to store (without UserID) and the names of the invalid fields.
//
// Gom mọi trường sai vào `bad` rồi trả một lần, app dev thấy hết lỗi trong một response.
// str và oneOf là hàm cục bộ (lambda) dùng chung biến bad.
func (r Report) Validate() (db.Installation, []string) {
	var bad []string
	str := func(name string, v *string, maxLen int) string {
		if v == nil || strings.TrimSpace(*v) == "" || utf8.RuneCountInString(*v) > maxLen {
			bad = append(bad, name)
			return ""
		}
		return strings.TrimSpace(*v)
	}
	oneOf := func(name string, v *string, allowed ...string) string {
		if v != nil {
			for _, a := range allowed {
				if *v == a {
					return a
				}
			}
		}
		bad = append(bad, name)
		return ""
	}

	var in db.Installation
	if r.InstallationID == nil || !uuidRe.MatchString(*r.InstallationID) {
		bad = append(bad, "installationId")
	} else {
		in.ID = strings.ToLower(*r.InstallationID)
	}
	in.Platform = oneOf("platform", r.Platform, "android", "ios")
	switch in.Platform {
	case "ios":
		in.Flavor = oneOf("flavor", r.Flavor, "dev", "qa", "prod")
	case "android":
		in.Flavor = oneOf("flavor", r.Flavor, "dev", "qa", "stg", "prod")
	default:
		in.Flavor = oneOf("flavor", r.Flavor, "dev", "qa", "stg", "prod") // platform already reported invalid
	}
	in.AppVersion = str("appVersion", r.AppVersion, maxVersionLen)
	if r.BuildNumber == nil || *r.BuildNumber < 0 {
		bad = append(bad, "buildNumber")
	} else {
		in.BuildNumber = *r.BuildNumber
	}
	in.OSVersion = str("osVersion", r.OSVersion, maxVersionLen)
	in.DeviceModel = str("deviceModel", r.DeviceModel, maxModelLen)
	in.Locale = oneOf("locale", r.Locale, "en", "vi")
	if r.PushEnabled == nil {
		bad = append(bad, "pushEnabled")
	} else {
		in.PushEnabled = *r.PushEnabled
	}
	return in, bad
}

// Service implements the heartbeat use cases.
type Service struct {
	store Store
	clock clock.Clock
}

// NewService builds the service.
func NewService(store Store, clk clock.Clock) *Service {
	return &Service{store: store, clock: clk}
}

// Record upserts the installation (first_seen_at is kept). userID "" = anonymous.
func (s *Service) Record(ctx context.Context, in db.Installation, userID string) error {
	in.UserID = userID
	return s.store.UpsertInstallation(ctx, in, s.clock.Now().UnixMilli())
}

// CleanupExpired deletes installations silent for more than Retention.
func (s *Service) CleanupExpired(ctx context.Context) (int64, error) {
	return s.store.DeleteInstallationsSeenBefore(ctx, s.clock.Now().Add(-Retention).UnixMilli())
}

// Handler serves POST /v1/heartbeat.
type Handler struct {
	svc  *Service
	auth auth.Authenticator
	log  *slog.Logger
}

// NewHandler builds the handler.
func NewHandler(svc *Service, a auth.Authenticator, log *slog.Logger) *Handler {
	return &Handler{svc: svc, auth: a, log: log}
}

// Register adds the route to mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/heartbeat", h.post)
}

// optionalUser returns the user of a valid Bearer token. No token, a bad or
// expired one, or even an auth backend error all mean anonymous: a heartbeat
// must never make the app sign the user out (api.md §11.1).
func (h *Handler) optionalUser(r *http.Request) string {
	token := auth.BearerToken(r)
	if token == "" {
		return ""
	}
	p, err := h.auth.Authenticate(r.Context(), token)
	if err != nil {
		if !errors.Is(err, auth.ErrUnauthorized) {
			h.log.WarnContext(r.Context(), "heartbeat: authenticate failed, treated as anonymous", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		}
		return ""
	}
	auth.SetRequestUser(r.Context(), p.UserID)
	return p.UserID
}

func (h *Handler) post(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var rep Report
	if !httpx.DecodeJSON(w, r, &rep) {
		return
	}
	in, bad := rep.Validate()
	if len(bad) > 0 {
		httpx.WriteErrorDetail(w, r, http.StatusBadRequest, httpx.ErrorDetail{Code: httpx.CodeInvalidBody, Message: "Invalid heartbeat", Fields: bad})
		return
	}
	if err := h.svc.Record(r.Context(), in, h.optionalUser(r)); err != nil {
		h.log.ErrorContext(r.Context(), "record heartbeat failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternalError, "Internal server error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
