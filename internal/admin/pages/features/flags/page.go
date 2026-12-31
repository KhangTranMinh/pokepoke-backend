// Package flags is the Feature flags page: it switches features on and off
// (docs/api.md §13). Every write has two steps: the first POST shows what would
// change, the /apply one does it. Accounts are found by their exact email, sent
// only in a POST body; later steps carry the user id.
package flags

import (
	"context"
	"embed"
	"net/http"
	"strconv"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	featureflags "github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

//go:embed *.html
var files embed.FS

// historyRows are shown; historyScan are read, to tell the first save of a flag
// from a later return to the defaults.
const (
	historyRows = 20
	historyScan = 500
)

// Flags edits the feature flags (implemented by *flags.Service).
type Flags interface {
	Settings(key string) (featureflags.Settings, int)
	Save(ctx context.Context, key string, v featureflags.Settings, actor, requestID string) (bool, error)
	SetUser(ctx context.Context, key, userID string, on bool, actor, requestID string) (bool, error)
	Users(ctx context.Context, key string) ([]db.FlagUser, error)
	History(ctx context.Context, key string, limit int) ([]db.FlagHistoryEntry, error)
}

// Accounts finds accounts (implemented by *account.Service).
type Accounts interface {
	User(ctx context.Context, id string) (db.User, bool, error)
	UserByEmail(ctx context.Context, email string) (db.User, bool, error)
}

// Deps is what the page needs.
type Deps struct {
	Flags    Flags
	Accounts Accounts
}

// Page is the Feature flags page.
type Page struct {
	*sharedui.Screen
	flags    Flags
	accounts Accounts
}

// NewPage parses the templates of the page.
func NewPage(site *sharedui.Site, d Deps) (*Page, error) {
	screen, err := site.Screen("features", files, sharedui.Options{Columns: Columns()})
	if err != nil {
		return nil, err
	}
	return &Page{Screen: screen, flags: d.Flags, accounts: d.Accounts}, nil
}

// Routes registers the routes of the page.
func (h *Page) Routes(handle sharedui.Handle) {
	handle("GET "+menu.PathFeatures, h.getPage)
	handle("POST "+menu.PathFeatures, h.postReview)
	handle("POST "+menu.PathFeatures+"/apply", h.postApply)
	handle("POST "+menu.PathFeatures+"/users", h.postUserAddReview)
	handle("POST "+menu.PathFeatures+"/users/apply", h.postUserAddApply)
	handle("POST "+menu.PathFeatures+"/users/remove", h.postUserRemoveReview)
	handle("POST "+menu.PathFeatures+"/users/remove/apply", h.postUserRemoveApply)
}

// flagRow is one flag in the list.
type flagRow struct {
	featureflags.Definition
	Settings featureflags.Settings
	Users    int
	Unseen   string // why nobody gets it although it is switched on
}

type flagUserRow struct {
	ID, Name, Email string // Email is masked
	AddedAt         time.Time
	AddedBy         string
}

// flagDetail is the edit view of one flag.
type flagDetail struct {
	featureflags.Definition
	Current featureflags.Settings
	// Form values as typed, so a rejected form shows them again.
	Form       featureflags.Settings
	Percent    string
	Errors     featureflags.ValidationError
	Message    string // e.g. nothing to change
	EmailError string
	Users      []flagUserRow
	Unseen     string // see flagRow
}

// flagHistoryRow is one line of the change history. A settings change has
// Changes, First or Raw; all three empty = a save that changed nothing.
type flagHistoryRow struct {
	At         time.Time
	Key, Who   string
	Changes    []widget.Change
	First      string       // the first save of the flag, in one line
	All        []form.Field // the settings after the change
	Raw        string       // a stored line that can not be read, as it is
	UserAction string       // "Added" / "Removed"
	User       string       // masked email, "" = account deleted
}

type featuresData struct {
	CSRF    string
	Notice  string
	Rows    []flagRow     // the list
	Detail  *flagDetail   // one flag
	Confirm *form.Confirm // step one of a write
	History []flagHistoryRow
}

// unseen says why nobody gets a feature that is switched on, "" when somebody
// can or it is off. The default rollout is 0%, which is easy to overlook.
func unseen(s featureflags.Settings, users int) string {
	switch {
	case !s.Enabled:
		return ""
	case !s.Android && !s.IOS:
		return "Switched on, but nobody gets it: both platforms are off."
	case s.Percent == 0 && users == 0:
		return "Switched on, but nobody gets it: the rollout is 0% and no user is listed. Use 100 for everyone."
	}
	return ""
}

var doneNotices = map[string]string{
	"saved":   "Saved. It is in effect now.",
	"added":   "User added. The feature is on for them now, if it is switched on.",
	"removed": "User removed. It is in effect now.",
}

func (h *Page) detail(key string) (*flagDetail, bool) {
	def, ok := featureflags.Lookup(key)
	if !ok {
		return nil, false
	}
	cur, users := h.flags.Settings(key)
	return &flagDetail{Definition: def, Current: cur, Form: cur, Percent: strconv.Itoa(cur.Percent), Unseen: unseen(cur, users)}, true
}

// renderFeatures renders the list (detail == nil) or one flag.
func (h *Page) renderFeatures(w http.ResponseWriter, r *http.Request, status int, detail *flagDetail, notice string) {
	var errs []string
	d := featuresData{CSRF: h.SessionCSRF(r), Notice: notice, Detail: detail}
	key := ""
	if detail != nil {
		key = detail.Key
		users, err := h.flags.Users(r.Context(), key)
		if err != nil {
			h.LoadErr(r, "users", err, &errs)
		}
		for _, u := range users {
			detail.Users = append(detail.Users, flagUserRow{ID: u.ID, Name: u.DisplayName, Email: format.MaskEmail(u.Email), AddedAt: format.MsTime(u.AddedAt), AddedBy: u.AddedBy})
		}
	} else {
		for _, def := range featureflags.Definitions() {
			s, n := h.flags.Settings(def.Key)
			d.Rows = append(d.Rows, flagRow{Definition: def, Settings: s, Users: n, Unseen: unseen(s, n)})
		}
	}
	history, err := h.flags.History(r.Context(), key, historyScan)
	if err != nil {
		h.LoadErr(r, "change history", err, &errs)
	}
	rows := historyRowsOf(history)
	d.History = rows[:min(len(rows), historyRows)]
	h.Render(w, r, status, h.WithErrors(h.View(r, "features", d), errs))
}

func (h *Page) getPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var detail *flagDetail
	if key := q.Get("key"); key != "" {
		var ok bool
		if detail, ok = h.detail(key); !ok {
			http.Error(w, "unknown feature", http.StatusNotFound)
			return
		}
	}
	h.renderFeatures(w, r, http.StatusOK, detail, doneNotices[q.Get("done")])
}
