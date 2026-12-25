package admin

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// The App page edits the app version gate in two steps: POST /admin/app shows
// what would change, POST /admin/app/apply stores it.

const (
	appPath        = "/admin/app"
	appHistoryRows = 10
	maxFormBytes   = 8 << 10
	csrfField      = "csrf"
)

var appPlatforms = []string{appconfig.Android, appconfig.IOS}

// csrfToken is bound to the session: HMAC keyed by the session token, which
// another site can neither read (HttpOnly) nor guess.
func csrfToken(session string) string {
	mac := hmac.New(sha256.New, []byte(session))
	mac.Write([]byte("pokepoke-admin-csrf"))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (h *Handler) sessionCSRF(r *http.Request) string {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return "" // unreachable behind authed
	}
	return csrfToken(c.Value)
}

// appCard is the current rules of one platform and its edit form.
type appCard struct {
	Platform string
	Current  appconfig.Info
	Form     appconfig.Settings // values shown in the inputs
	Errors   appconfig.ValidationError
	Message  string // e.g. nothing to change
	Below    int64  // active devices older than the form's minimum
	BelowMin string // that minimum; "" = nothing to count
}

// appChange is one line of the confirmation summary.
type appChange struct {
	Name, Old, New string
}

type appConfirm struct {
	Platform   string
	Form       appconfig.Settings
	Changes    []appChange
	Blocked    int64 // active devices older than the new minimum
	CountKnown bool
}

type appData struct {
	CSRF    string
	Saved   string // platform just saved
	Cards   []appCard
	Confirm *appConfirm // nil = the form page
	History []db.AppConfigChange
}

// belowMin counts the installations of platform seen in the last 30 days whose
// version is older than minVersion.
func belowMin(rows []db.BreakdownRow, platform, minVersion string) (n int64) {
	floor, ok := appconfig.ParseVersion(minVersion)
	if !ok {
		return 0
	}
	for _, r := range rows {
		if v, ok := appconfig.ParseVersion(r.AppVersion); ok && r.Platform == platform && v.Compare(floor) < 0 {
			n += r.Active30d
		}
	}
	return n
}

func currentSettings(info appconfig.Info) appconfig.Settings {
	s := appconfig.Settings{MinVersion: info.MinVersion}
	if info.LatestVersion != nil {
		s.LatestVersion = *info.LatestVersion
	}
	if info.UpdateURL != nil {
		s.UpdateURL = *info.UpdateURL
	}
	return s
}

// renderApp renders the form page; edit, when not nil, replaces the card of its platform.
func (h *Handler) renderApp(w http.ResponseWriter, r *http.Request, status int, edit *appCard) {
	var errs []string
	d := appData{CSRF: h.sessionCSRF(r), Saved: oneOf(r.URL.Query().Get("saved"), appPlatforms...)}
	devices, err := h.cfg.Source.InstallationBreakdown(r.Context(), h.cfg.Clock.Now())
	if err != nil {
		h.loadErr(r, "device counts", err, &errs)
	}
	policy := h.cfg.Apps.Policy()
	for _, platform := range appPlatforms {
		info, _ := policy.Info(platform) // both platforms are known
		card := appCard{Platform: platform, Current: info, Form: currentSettings(info)}
		if edit != nil && edit.Platform == platform {
			card.Form, card.Errors, card.Message = edit.Form, edit.Errors, edit.Message
		}
		if _, bad := card.Errors[appconfig.FieldMin]; !bad && card.Form.MinVersion != appconfig.NoMinimum {
			card.BelowMin = card.Form.MinVersion
			card.Below = belowMin(devices, platform, card.Form.MinVersion)
		}
		d.Cards = append(d.Cards, card)
	}
	if d.History, err = h.cfg.Apps.History(r.Context(), appHistoryRows); err != nil {
		h.loadErr(r, "change history", err, &errs)
	}
	h.render(w, r, status, "app", h.withErrors(h.page(r, "app", d), errs))
}

func (h *Handler) app(w http.ResponseWriter, r *http.Request) {
	h.renderApp(w, r, http.StatusOK, nil)
}

// csrfForm parses a submitted form (size-limited) and checks its CSRF token.
// false = it has answered already.
func (h *Handler) csrfForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return false
	}
	want := h.sessionCSRF(r)
	if want == "" || !hmac.Equal([]byte(r.PostFormValue(csrfField)), []byte(want)) {
		h.cfg.Log.WarnContext(r.Context(), "admin: bad CSRF token", "requestId", httpx.RequestIDFrom(r.Context()), "path", r.URL.Path)
		http.Error(w, "forbidden: reload the page and try again", http.StatusForbidden)
		return false
	}
	return true
}

// appForm reads and checks a submitted form. false = it has answered already.
func (h *Handler) appForm(w http.ResponseWriter, r *http.Request) (platform string, s appconfig.Settings, ok bool) {
	if !h.csrfForm(w, r) {
		return "", s, false
	}
	platform = r.PostFormValue("platform")
	if !slices.Contains(appPlatforms, platform) {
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

// appReview is step one: the summary of the change, nothing is stored.
func (h *Handler) appReview(w http.ResponseWriter, r *http.Request) {
	platform, s, ok := h.appForm(w, r)
	if !ok {
		return
	}
	info, _ := h.cfg.Apps.Policy().Info(platform)
	old := currentSettings(info)
	c := &appConfirm{Platform: platform, Form: s}
	for _, f := range []appChange{
		{"Minimum version", old.MinVersion, s.MinVersion},
		{"Latest version", old.LatestVersion, s.LatestVersion},
		{"Update URL", old.UpdateURL, s.UpdateURL},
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
	devices, err := h.cfg.Source.InstallationBreakdown(r.Context(), h.cfg.Clock.Now())
	if err != nil {
		h.loadErr(r, "device counts", err, &errs)
	} else {
		c.Blocked, c.CountKnown = belowMin(devices, platform, s.MinVersion), true
	}
	h.render(w, r, http.StatusOK, "app", h.withErrors(h.page(r, "app", appData{CSRF: h.sessionCSRF(r), Confirm: c}), errs))
}

// appApply is step two: the confirmed values are stored.
//
// Lưu xong thì redirect (303) thay vì trả HTML luôn, để user bấm F5 không gửi lại form lần nữa.
func (h *Handler) appApply(w http.ResponseWriter, r *http.Request) {
	platform, s, ok := h.appForm(w, r)
	if !ok {
		return
	}
	rid := httpx.RequestIDFrom(r.Context())
	if _, err := h.cfg.Apps.Save(r.Context(), platform, s, h.cfg.Username, rid); err != nil {
		h.cfg.Log.ErrorContext(r.Context(), "admin: save app config failed", "requestId", rid, "platform", platform, "error", err)
		http.Error(w, "could not save, nothing was changed (see the log page)", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, appPath+"?saved="+platform, http.StatusSeeOther)
}

// changedAt is the time of a history entry.
func changedAt(c db.AppConfigChange) time.Time { return time.UnixMilli(c.ChangedAt) }
