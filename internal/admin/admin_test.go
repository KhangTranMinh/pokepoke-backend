package admin_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
	httpserver "github.com/KhangTranMinh/pokepoke-backend/internal/platform/server"
)

func TestNewHandler_RejectsAnInvalidOrEmptyHash(t *testing.T) {
	for _, bad := range []string{"", "plain", "$2a$10$short"} {
		if _, err := admin.NewHandler(admin.Config{PasswordHash: bad, BaseURL: server.BaseURL}); err == nil {
			t.Errorf("hash %q accepted", bad)
		}
	}
}

func TestNewHandler_RejectsABadBaseURL(t *testing.T) {
	if _, err := admin.NewHandler(admin.Config{PasswordHash: server.HashOf(t, "x"), BaseURL: "pokepoke"}); err == nil {
		t.Fatal("bad base url accepted")
	}
}

func TestDisabledDashboard_EveryAdminPathIs404(t *testing.T) {
	// Without a hash main registers no admin route: the router's 404 answers.
	h := httpserver.NewHandler(slog.New(slog.NewTextHandler(io.Discard, nil)), fakeCatalog{})
	for _, p := range []string{"/admin", "/admin/", "/admin/login", "/admin/operations/devices", "/admin/monitor/logs", "/admin/static/style.css", "/admin/static/admin.js"} {
		for _, m := range []string{http.MethodGet, http.MethodPost} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(m, p, nil))
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s %s = %d, want 404", m, p, rec.Code)
			}
		}
	}
}

type fakeCatalog struct{}

func (fakeCatalog) CatalogSynced(context.Context) (bool, error) { return true, nil }
