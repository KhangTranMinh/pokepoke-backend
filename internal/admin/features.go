package admin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// The Features page switches features on and off (docs/api.md §13). Every write
// has two steps: the first POST shows what would change, the /apply one does it.
// Accounts are found by their exact email, sent only in a POST body; later
// steps carry the user id.

const (
	featuresPath       = "/admin/features"
	featureHistoryRows = 20
)

// FeatureFlags edits the feature flags (implemented by *flags.Service).
type FeatureFlags interface {
	Settings(key string) (flags.Settings, int)
	Save(ctx context.Context, key string, v flags.Settings, actor, requestID string) (bool, error)
	SetUser(ctx context.Context, key, userID string, on bool, actor, requestID string) (bool, error)
	Users(ctx context.Context, key string) ([]db.FlagUser, error)
	User(ctx context.Context, id string) (db.User, bool, error)
	UserByEmail(ctx context.Context, email string) (db.User, bool, error)
	History(ctx context.Context, key string, limit int) ([]db.FlagHistoryEntry, error)
}

// flagRow is one flag in the list.
type flagRow struct {
	flags.Definition
	Settings flags.Settings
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
	flags.Definition
	Current flags.Settings
	// Form values as typed, so a rejected form shows them again.
	Form       flags.Settings
	Percent    string
	Errors     flags.ValidationError
	Message    string // e.g. nothing to change
	EmailError string
	Users      []flagUserRow
	Unseen     string // see flagRow
}

type hiddenField struct{ Name, Value string }

// flagConfirm is step one of any write: what will happen and the form doing it.
type flagConfirm struct {
	Key, Title, Action string
	Changes            []appChange
	Warning            string // "" = none
	Note               string
	Fields             []hiddenField
}

type flagHistoryRow struct {
	At         time.Time
	Key, Who   string
	Old, New   string // settings change
	UserAction string // "added" / "removed"
	User       string // masked email, "" = account deleted
}

type featuresData struct {
	CSRF    string
	Notice  string
	Rows    []flagRow    // the list
	Detail  *flagDetail  // one flag
	Confirm *flagConfirm // step one of a write
	History []flagHistoryRow
}

// maskEmail keeps the first character and the domain: a***@example.com.
func maskEmail(email string) string {
	at := strings.LastIndexByte(email, '@')
	if at <= 0 {
		return "***"
	}
	_, size := utf8.DecodeRuneInString(email)
	return email[:size] + "***" + email[at:]
}

// unseen says why nobody gets a feature that is switched on, "" when somebody
// can or it is off. The default rollout is 0%, which is easy to overlook.
func unseen(s flags.Settings, users int) string {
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

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func checked(b bool) string {
	if b {
		return "on"
	}
	return ""
}

var doneNotices = map[string]string{
	"saved":   "Saved. It is in effect now.",
	"added":   "User added. The feature is on for them now, if it is switched on.",
	"removed": "User removed. It is in effect now.",
}

func (h *Handler) detail(key string) (*flagDetail, bool) {
	def, ok := flags.Lookup(key)
	if !ok {
		return nil, false
	}
	cur, users := h.cfg.Flags.Settings(key)
	return &flagDetail{Definition: def, Current: cur, Form: cur, Percent: strconv.Itoa(cur.Percent), Unseen: unseen(cur, users)}, true
}

// renderFeatures renders the list (detail == nil) or one flag.
func (h *Handler) renderFeatures(w http.ResponseWriter, r *http.Request, status int, detail *flagDetail, notice string) {
	var errs []string
	d := featuresData{CSRF: h.sessionCSRF(r), Notice: notice, Detail: detail}
	key := ""
	if detail != nil {
		key = detail.Key
		users, err := h.cfg.Flags.Users(r.Context(), key)
		if err != nil {
			h.loadErr(r, "users", err, &errs)
		}
		for _, u := range users {
			detail.Users = append(detail.Users, flagUserRow{ID: u.ID, Name: u.DisplayName, Email: maskEmail(u.Email), AddedAt: msTime(u.AddedAt), AddedBy: u.AddedBy})
		}
	} else {
		for _, def := range flags.Definitions() {
			s, n := h.cfg.Flags.Settings(def.Key)
			d.Rows = append(d.Rows, flagRow{Definition: def, Settings: s, Users: n, Unseen: unseen(s, n)})
		}
	}
	history, err := h.cfg.Flags.History(r.Context(), key, featureHistoryRows)
	if err != nil {
		h.loadErr(r, "change history", err, &errs)
	}
	for _, e := range history {
		row := flagHistoryRow{At: msTime(e.ChangedAt), Key: e.Key, Who: e.ChangedBy, Old: e.Old, New: e.New}
		if e.Action != db.FlagUpdated {
			row.UserAction = "added"
			if e.Action == db.FlagUserRemoved {
				row.UserAction = "removed"
			}
			if e.UserEmail != "" {
				row.User = maskEmail(e.UserEmail)
			}
		}
		d.History = append(d.History, row)
	}
	h.render(w, r, status, "features", h.withErrors(h.page(r, "features", d), errs))
}

func (h *Handler) features(w http.ResponseWriter, r *http.Request) {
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

func (h *Handler) renderConfirm(w http.ResponseWriter, r *http.Request, c *flagConfirm) {
	h.render(w, r, http.StatusOK, "features", h.page(r, "features", featuresData{CSRF: h.sessionCSRF(r), Confirm: c}))
}

// featureForm checks the CSRF token and the key of a submitted form. false =
// it has answered already.
func (h *Handler) featureForm(w http.ResponseWriter, r *http.Request) (*flagDetail, bool) {
	if !h.csrfForm(w, r) {
		return nil, false
	}
	d, ok := h.detail(r.PostFormValue("key"))
	if !ok {
		http.Error(w, "unknown feature", http.StatusBadRequest)
		return nil, false
	}
	return d, true
}

// settingsForm reads and checks the settings form. false = it has answered.
func (h *Handler) settingsForm(w http.ResponseWriter, r *http.Request) (*flagDetail, flags.Settings, bool) {
	d, ok := h.featureForm(w, r)
	if !ok {
		return nil, flags.Settings{}, false
	}
	field := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	percent := field(flags.FieldPercent)
	s, err := flags.Parse(field("enabled") != "", field("android") != "", field("ios") != "",
		field(flags.FieldMinAndroid), field(flags.FieldMinIOS), percent)
	var invalid flags.ValidationError
	if errors.As(err, &invalid) {
		d.Form, d.Percent, d.Errors = s, percent, invalid
		h.renderFeatures(w, r, http.StatusBadRequest, d, "")
		return nil, s, false
	}
	return d, s, true
}

func (h *Handler) featureReview(w http.ResponseWriter, r *http.Request) {
	d, s, ok := h.settingsForm(w, r)
	if !ok {
		return
	}
	old := d.Current
	var changes []appChange
	for _, c := range []appChange{
		{"Switched", onOff(old.Enabled), onOff(s.Enabled)},
		{"Android", onOff(old.Android), onOff(s.Android)},
		{"Android minimum version", old.MinAndroid, s.MinAndroid},
		{"iOS", onOff(old.IOS), onOff(s.IOS)},
		{"iOS minimum version", old.MinIOS, s.MinIOS},
		{"Rollout %", strconv.Itoa(old.Percent), strconv.Itoa(s.Percent)},
	} {
		if c.Old != c.New {
			changes = append(changes, c)
		}
	}
	if len(changes) == 0 {
		d.Message = "Nothing to change: these values are already in effect."
		h.renderFeatures(w, r, http.StatusOK, d, "")
		return
	}
	_, users := h.cfg.Flags.Settings(d.Key)
	h.renderConfirm(w, r, &flagConfirm{
		Key: d.Key, Title: "Confirm the change for " + d.Key, Action: featuresPath + "/apply", Changes: changes,
		Warning: unseen(s, users),
		Note:    "The change applies at once. Apps notice it the next time they ask for the features (at start, sign-in, or within about 5 minutes).",
		Fields: []hiddenField{
			{"enabled", checked(s.Enabled)}, {"android", checked(s.Android)}, {"ios", checked(s.IOS)},
			{flags.FieldMinAndroid, s.MinAndroid}, {flags.FieldMinIOS, s.MinIOS}, {flags.FieldPercent, strconv.Itoa(s.Percent)},
		},
	})
}

func (h *Handler) saveFailed(w http.ResponseWriter, r *http.Request, key string, err error) {
	h.cfg.Log.ErrorContext(r.Context(), "admin: save feature flag failed", "requestId", httpx.RequestIDFrom(r.Context()), "feature", key, "error", err)
	http.Error(w, "could not save, nothing was changed (see the log page)", http.StatusInternalServerError)
}

func redirectFeature(w http.ResponseWriter, r *http.Request, key, done string) {
	http.Redirect(w, r, featuresPath+"?"+url.Values{"key": {key}, "done": {done}}.Encode(), http.StatusSeeOther)
}

func (h *Handler) featureApply(w http.ResponseWriter, r *http.Request) {
	d, s, ok := h.settingsForm(w, r)
	if !ok {
		return
	}
	if _, err := h.cfg.Flags.Save(r.Context(), d.Key, s, h.cfg.Username, httpx.RequestIDFrom(r.Context())); err != nil {
		h.saveFailed(w, r, d.Key, err)
		return
	}
	redirectFeature(w, r, d.Key, "saved")
}

// featureUserAdd is step one of adding a user: find the account by its email.
func (h *Handler) featureUserAdd(w http.ResponseWriter, r *http.Request) {
	d, ok := h.featureForm(w, r)
	if !ok {
		return
	}
	u, found, err := h.cfg.Flags.UserByEmail(r.Context(), r.PostFormValue("email"))
	if err != nil {
		h.saveFailed(w, r, d.Key, err)
		return
	}
	if !found {
		d.EmailError = "No account has exactly this email."
		h.renderFeatures(w, r, http.StatusNotFound, d, "")
		return
	}
	h.confirmUser(w, r, d.Key, u, "Add this user to "+d.Key, "/users/apply",
		"They get this feature whatever the rollout percentage is, as long as it is switched on and their platform and version qualify.")
}

// featureUserRemove is step one of removing a user.
func (h *Handler) featureUserRemove(w http.ResponseWriter, r *http.Request) {
	d, u, ok := h.userForm(w, r)
	if !ok {
		return
	}
	h.confirmUser(w, r, d.Key, u, "Remove this user from "+d.Key, "/users/remove/apply",
		"They then get this feature only if the rollout percentage includes them.")
}

func (h *Handler) confirmUser(w http.ResponseWriter, r *http.Request, key string, u db.User, title, action, note string) {
	h.renderConfirm(w, r, &flagConfirm{
		Key: key, Title: title, Action: featuresPath + action,
		Note:   u.DisplayName + " (" + maskEmail(u.Email) + "). " + note,
		Fields: []hiddenField{{"user_id", u.ID}},
	})
}

// userForm reads a form naming an account by id. false = it has answered.
func (h *Handler) userForm(w http.ResponseWriter, r *http.Request) (*flagDetail, db.User, bool) {
	d, ok := h.featureForm(w, r)
	if !ok {
		return nil, db.User{}, false
	}
	u, found, err := h.cfg.Flags.User(r.Context(), r.PostFormValue("user_id"))
	if err != nil {
		h.saveFailed(w, r, d.Key, err)
		return nil, db.User{}, false
	}
	if !found {
		http.Error(w, "unknown user", http.StatusNotFound)
		return nil, db.User{}, false
	}
	return d, u, true
}

func (h *Handler) setFeatureUser(w http.ResponseWriter, r *http.Request, on bool, done string) {
	d, u, ok := h.userForm(w, r)
	if !ok {
		return
	}
	if _, err := h.cfg.Flags.SetUser(r.Context(), d.Key, u.ID, on, h.cfg.Username, httpx.RequestIDFrom(r.Context())); err != nil {
		h.saveFailed(w, r, d.Key, err)
		return
	}
	redirectFeature(w, r, d.Key, done)
}

func (h *Handler) featureUserAddApply(w http.ResponseWriter, r *http.Request) {
	h.setFeatureUser(w, r, true, "added")
}

func (h *Handler) featureUserRemoveApply(w http.ResponseWriter, r *http.Request) {
	h.setFeatureUser(w, r, false, "removed")
}
