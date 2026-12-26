package flags

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/ui"
	featureflags "github.com/KhangTranMinh/pokepoke-backend/internal/feature/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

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

func (h *Page) renderConfirm(w http.ResponseWriter, r *http.Request, c *ui.Confirm) {
	h.Render(w, r, http.StatusOK, h.View(r, "features", featuresData{CSRF: h.SessionCSRF(r), Confirm: c}))
}

// featureForm checks the CSRF token and the key of a submitted form. false =
// it has answered already.
func (h *Page) featureForm(w http.ResponseWriter, r *http.Request) (*flagDetail, bool) {
	if !h.CSRFForm(w, r) {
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
func (h *Page) settingsForm(w http.ResponseWriter, r *http.Request) (*flagDetail, featureflags.Settings, bool) {
	d, ok := h.featureForm(w, r)
	if !ok {
		return nil, featureflags.Settings{}, false
	}
	field := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	percent := field(featureflags.FieldPercent)
	s, err := featureflags.Parse(field("enabled") != "", field("android") != "", field("ios") != "",
		field(featureflags.FieldMinAndroid), field(featureflags.FieldMinIOS), percent)
	var invalid featureflags.ValidationError
	if errors.As(err, &invalid) {
		d.Form, d.Percent, d.Errors = s, percent, invalid
		h.renderFeatures(w, r, http.StatusBadRequest, d, "")
		return nil, s, false
	}
	return d, s, true
}

func (h *Page) featureReview(w http.ResponseWriter, r *http.Request) {
	d, s, ok := h.settingsForm(w, r)
	if !ok {
		return
	}
	old := d.Current
	var changes []ui.Change
	for _, c := range []ui.Change{
		{Name: "Switched", Old: onOff(old.Enabled), New: onOff(s.Enabled)},
		{Name: "Android", Old: onOff(old.Android), New: onOff(s.Android)},
		{Name: "Android minimum version", Old: old.MinAndroid, New: s.MinAndroid},
		{Name: "iOS", Old: onOff(old.IOS), New: onOff(s.IOS)},
		{Name: "iOS minimum version", Old: old.MinIOS, New: s.MinIOS},
		{Name: "Rollout %", Old: strconv.Itoa(old.Percent), New: strconv.Itoa(s.Percent)},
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
	_, users := h.flags.Settings(d.Key)
	h.renderConfirm(w, r, &ui.Confirm{
		Key: d.Key, Title: "Confirm the change for " + d.Key, Action: ui.PathFeatures + "/apply", Changes: changes,
		Warning: unseen(s, users),
		Note:    "The change applies at once. Apps notice it the next time they ask for the features (at start, sign-in, or within about 5 minutes).",
		Fields: []ui.Field{
			{Name: "enabled", Value: checked(s.Enabled)}, {Name: "android", Value: checked(s.Android)}, {Name: "ios", Value: checked(s.IOS)},
			{Name: featureflags.FieldMinAndroid, Value: s.MinAndroid}, {Name: featureflags.FieldMinIOS, Value: s.MinIOS}, {Name: featureflags.FieldPercent, Value: strconv.Itoa(s.Percent)},
		},
	})
}

func (h *Page) saveFailed(w http.ResponseWriter, r *http.Request, key string, err error) {
	h.Log.ErrorContext(r.Context(), "admin: save feature flag failed", "requestId", httpx.RequestIDFrom(r.Context()), "feature", key, "error", err)
	http.Error(w, "could not save, nothing was changed (see the log page)", http.StatusInternalServerError)
}

func redirectFeature(w http.ResponseWriter, r *http.Request, key, done string) {
	http.Redirect(w, r, ui.PathFeatures+"?"+url.Values{"key": {key}, "done": {done}}.Encode(), http.StatusSeeOther)
}

func (h *Page) featureApply(w http.ResponseWriter, r *http.Request) {
	d, s, ok := h.settingsForm(w, r)
	if !ok {
		return
	}
	if _, err := h.flags.Save(r.Context(), d.Key, s, h.Username, httpx.RequestIDFrom(r.Context())); err != nil {
		h.saveFailed(w, r, d.Key, err)
		return
	}
	redirectFeature(w, r, d.Key, "saved")
}

// featureUserAdd is step one of adding a user: find the account by its email.
func (h *Page) featureUserAdd(w http.ResponseWriter, r *http.Request) {
	d, ok := h.featureForm(w, r)
	if !ok {
		return
	}
	u, found, err := h.flags.UserByEmail(r.Context(), r.PostFormValue("email"))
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
func (h *Page) featureUserRemove(w http.ResponseWriter, r *http.Request) {
	d, u, ok := h.userForm(w, r)
	if !ok {
		return
	}
	h.confirmUser(w, r, d.Key, u, "Remove this user from "+d.Key, "/users/remove/apply",
		"They then get this feature only if the rollout percentage includes them.")
}

func (h *Page) confirmUser(w http.ResponseWriter, r *http.Request, key string, u db.User, title, action, note string) {
	h.renderConfirm(w, r, &ui.Confirm{
		Key: key, Title: title, Action: ui.PathFeatures + action,
		Note:   u.DisplayName + " (" + ui.MaskEmail(u.Email) + "). " + note,
		Fields: []ui.Field{{Name: "user_id", Value: u.ID}},
	})
}

// userForm reads a form naming an account by id. false = it has answered.
func (h *Page) userForm(w http.ResponseWriter, r *http.Request) (*flagDetail, db.User, bool) {
	d, ok := h.featureForm(w, r)
	if !ok {
		return nil, db.User{}, false
	}
	u, found, err := h.flags.User(r.Context(), r.PostFormValue("user_id"))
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

func (h *Page) setFeatureUser(w http.ResponseWriter, r *http.Request, on bool, done string) {
	d, u, ok := h.userForm(w, r)
	if !ok {
		return
	}
	if _, err := h.flags.SetUser(r.Context(), d.Key, u.ID, on, h.Username, httpx.RequestIDFrom(r.Context())); err != nil {
		h.saveFailed(w, r, d.Key, err)
		return
	}
	redirectFeature(w, r, d.Key, done)
}

func (h *Page) featureUserAddApply(w http.ResponseWriter, r *http.Request) {
	h.setFeatureUser(w, r, true, "added")
}

func (h *Page) featureUserRemoveApply(w http.ResponseWriter, r *http.Request) {
	h.setFeatureUser(w, r, false, "removed")
}
