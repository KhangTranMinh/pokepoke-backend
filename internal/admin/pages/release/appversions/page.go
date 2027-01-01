// Package appversions edits the app version gate in two steps: POST /admin/release/app-versions
// shows what would change, POST /admin/release/app-versions/apply stores it.
package appversions

import (
	"context"
	"embed"
	"html/template"
	"net/http"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

//go:embed *.html
var files embed.FS

const historyRows = 10

var platforms = []string{appconfig.Android, appconfig.IOS}

// Apps is the app version gate (implemented by *appconfig.Service).
type Apps interface {
	Policy() appconfig.Policy
	Save(ctx context.Context, platform string, s appconfig.Settings, actor, requestID string) (bool, error)
	History(ctx context.Context, limit int) ([]db.AppConfigChange, error)
}

// Source is the device counts.
type Source interface {
	InstallationBreakdown(ctx context.Context, now time.Time) ([]db.BreakdownRow, error)
}

// Deps is what the page needs.
type Deps struct {
	Apps   Apps
	Source Source
}

// Page is the App versions page.
type Page struct {
	*sharedui.Screen
	apps   Apps
	source Source
}

// NewPage parses the templates of the page.
func NewPage(site *sharedui.Site, d Deps) (*Page, error) {
	screen, err := site.Screen("app", files, sharedui.Options{Columns: Columns(), Funcs: template.FuncMap{"changed": changedAt, "changes": changedSettings, "version": version}})
	if err != nil {
		return nil, err
	}
	return &Page{Screen: screen, apps: d.Apps, source: d.Source}, nil
}

// Routes registers the routes of the page.
func (h *Page) Routes(handle sharedui.Handle) {
	handle("GET "+menu.PathApp, h.getPage)
	handle("POST "+menu.PathApp, h.postReview)
	handle("POST "+menu.PathApp+"/apply", h.postApply)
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

type appConfirm struct {
	Platform   string
	Form       appconfig.Settings
	Changes    []widget.Change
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
func (h *Page) renderApp(w http.ResponseWriter, r *http.Request, status int, edit *appCard) {
	var errs []string
	d := appData{CSRF: h.SessionCSRF(r), Saved: table.OneOf(r.URL.Query().Get("saved"), platforms...)}
	devices, err := h.source.InstallationBreakdown(r.Context(), h.Clock.Now())
	if err != nil {
		h.LoadErr(r, "device counts", err, &errs)
	}
	policy := h.apps.Policy()
	for _, platform := range platforms {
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
	if d.History, err = h.apps.History(r.Context(), historyRows); err != nil {
		h.LoadErr(r, "change history", err, &errs)
	}
	h.Render(w, r, status, h.WithErrors(h.View(r, "app", d), errs))
}

func (h *Page) getPage(w http.ResponseWriter, r *http.Request) {
	h.renderApp(w, r, http.StatusOK, nil)
}

// changedAt is the time of a history entry.
func changedAt(c db.AppConfigChange) time.Time { return time.UnixMilli(c.ChangedAt) }
