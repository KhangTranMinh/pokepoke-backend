package appversions

// Sửa phiên bản app: xem lại rồi ghi.

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// appForm reads and checks a submitted form. false = it has answered already.
func (h *Page) appForm(w http.ResponseWriter, r *http.Request) (platform string, s appconfig.Settings, ok bool) {
	if !h.CSRFForm(w, r) {
		return "", s, false
	}
	platform = r.PostFormValue("platform")
	if !slices.Contains(platforms, platform) {
		http.Error(w, "unknown platform", http.StatusBadRequest)
		return "", s, false
	}
	field := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	s = appconfig.Settings{MinVersion: field(appconfig.FieldMin), LatestVersion: field(appconfig.FieldLatest), UpdateURL: field(appconfig.FieldURL)}
	var invalid appconfig.ValidationError
	if errors.As(appconfig.Validate(s), &invalid) {
		h.renderApp(w, r, http.StatusBadRequest, &appCard{Platform: platform, Form: s, Errors: invalid})
		return "", s, false
	}
	return platform, s, true
}

// postReview is step one: the summary of the change, nothing is stored.
func (h *Page) postReview(w http.ResponseWriter, r *http.Request) {
	platform, s, ok := h.appForm(w, r)
	if !ok {
		return
	}
	info, _ := h.apps.Policy().Info(platform)
	old := currentSettings(info)
	c := &appConfirm{Platform: platform, Form: s}
	for _, f := range []widget.Change{
		{Name: "Minimum version", Old: old.MinVersion, New: s.MinVersion},
		{Name: "Latest version", Old: old.LatestVersion, New: s.LatestVersion},
		{Name: "Update URL", Old: old.UpdateURL, New: s.UpdateURL},
	} {
		if f.Old != f.New {
			c.Changes = append(c.Changes, f)
		}
	}
	if len(c.Changes) == 0 {
		h.renderApp(w, r, http.StatusOK, &appCard{Platform: platform, Form: s, Message: "Nothing to change: these values are already in effect."})
		return
	}
	var errs []string
	devices, err := h.source.InstallationBreakdown(r.Context(), h.Clock.Now())
	if err != nil {
		h.LoadErr(r, "device counts", err, &errs)
	} else {
		c.Blocked, c.CountKnown = belowMin(devices, platform, s.MinVersion), true
	}
	h.Render(w, r, http.StatusOK, h.WithErrors(h.View(r, "app", appData{CSRF: h.SessionCSRF(r), Confirm: c}), errs))
}

// postApply is step two: the confirmed values are stored.
//
// Lưu xong thì redirect (303) thay vì trả HTML luôn, để user bấm F5 không gửi lại form lần nữa.
func (h *Page) postApply(w http.ResponseWriter, r *http.Request) {
	platform, s, ok := h.appForm(w, r)
	if !ok {
		return
	}
	rid := httpx.RequestIDFrom(r.Context())
	if _, err := h.apps.Save(r.Context(), platform, s, h.Username, rid); err != nil {
		h.Log.ErrorContext(r.Context(), "admin: save app config failed", "requestId", rid, "platform", platform, "error", err)
		http.Error(w, "could not save, nothing was changed (see the log page)", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, menu.PathApp+"?saved="+platform, http.StatusSeeOther) //nolint:gosec // G710: a path of this dashboard, the values are encoded or checked above
}
