package admin

// The Campaigns page keeps the CRM campaigns of docs/plan.md §13.8: the list
// with its numbers and the emergency stop. Everything else is a dialog:
// create and edit (campaigns_form.go), preview and test (campaigns_test_send.go),
// and start / pause / end / stop, each in two steps.

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/campaign"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

const campaignsPath = "/admin/campaigns"

// Campaigns keeps and runs the campaigns (implemented by *campaign.Service).
type Campaigns interface {
	List(ctx context.Context) ([]campaign.Campaign, error)
	Get(ctx context.Context, id int64) (campaign.Campaign, error)
	Save(ctx context.Context, c campaign.Change) (int64, error)
	SetStatus(ctx context.Context, id, revision int64, action, actor string) error
	Stopped(ctx context.Context) (campaign.Stop, error)
	SetStopped(ctx context.Context, on bool, actor string) error
	Preview(ctx context.Context, id int64, userID string) (campaign.Preview, error)
	SendTest(ctx context.Context, id int64, userID string, inApp, push bool) error
	Devices(ctx context.Context) (devices, accounts int64, err error)
	Report(ctx context.Context, id int64) (campaign.Report, error)
}

type campaignRow struct {
	ID, Revision                 int64
	Name, Kind, When, Audience   string
	State                        pill
	Numbers                      campaign.Numbers
	CanEdit, CanStart, CanPause  bool
	CanEnd, Resume, Broken       bool
	InApp, Push                  bool
	EditURL, PreviewURL, TestURL string
	ReportURL                    string // "" for a draft: nothing to count
}

type campaignsData struct {
	CSRF, Notice, Message string // Message: why nothing was done
	FlagOff               bool
	Devices, Accounts     int64 // registered for push
	Stop                  campaign.Stop
	Rows                  []campaignRow

	Confirm *flagConfirm
	Form    *campaignForm
	Preview *campaignPreview
	Test    *campaignTest
	Report  *campaignReport
}

var campaignNotices = map[string]string{
	"saved":     "Saved.",
	"started":   "Running. The job looks at it within 30 seconds.",
	"paused":    "Paused. Waiting messages are held.",
	"ended":     "Ended. Nothing of it will be delivered.",
	"stopped":   "Emergency stop on. Waiting messages were cancelled.",
	"released":  "Emergency stop off.",
	"tested":    "Test sent. A push leaves within 30 seconds; open or resume the app for an in-app message.",
	"duplicate": "This form had already been sent, so nothing was done a second time.",
}

var campaignStates = map[string]string{campaign.StatusDraft: "neutral", campaign.StatusRunning: "ok", campaign.StatusPaused: "warn", campaign.StatusEnded: "neutral"}

func (h *Handler) campaignsFailed(w http.ResponseWriter, r *http.Request, err error) {
	h.cfg.Log.ErrorContext(r.Context(), "admin: campaigns failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	http.Error(w, "something failed (see the log page)", http.StatusInternalServerError)
}

func (h *Handler) renderCampaigns(w http.ResponseWriter, r *http.Request, status int, d campaignsData, errs []string) {
	d.CSRF = h.sessionCSRF(r)
	h.render(w, r, status, "campaigns", h.withErrors(h.page(r, "campaigns", d), errs))
}

func vietnam(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(journey.Zone).Format("2 Jan 2006 15:04")
}

// campaignWhen is when a campaign sends, in words.
func campaignWhen(d campaign.Definition) string {
	var s string
	if d.Kind == campaign.KindOnce {
		s = "once, when started"
		if !d.SendAt.IsZero() {
			s = "once, " + vietnam(d.SendAt) + " (VN)"
		}
	} else {
		s = journey.Label(d.Trigger) + ", wait " + waitWords(d.Wait)
	}
	if d.Goal != "" {
		s += ", unless " + journey.Label(d.Goal)
	}
	return s
}

func waitWords(d time.Duration) string {
	if d == 0 {
		return "0 min"
	}
	return humanDuration(d)
}

// segmentNames of the saved segments by id.
func (h *Handler) segmentNames(r *http.Request, errs *[]string) (map[int64]string, []campaignOption) {
	list, err := h.cfg.Segments.List(r.Context())
	if err != nil {
		h.loadErr(r, "segments", err, errs)
	}
	names := map[int64]string{}
	options := make([]campaignOption, 0, len(list))
	for _, s := range list {
		name := s.Name
		if s.Err != nil {
			name += " (can not be read)"
		}
		names[s.ID] = name
		options = append(options, campaignOption{Value: strconv.FormatInt(s.ID, 10), Label: name})
	}
	return names, options
}

func audienceWords(id int64, names map[int64]string) string {
	if id == 0 {
		return "everyone"
	}
	if n, ok := names[id]; ok {
		return n
	}
	return "deleted segment"
}

// listData is the page under every dialog.
func (h *Handler) listData(r *http.Request, errs *[]string) campaignsData {
	d := campaignsData{}
	var err error
	if d.Stop, err = h.cfg.Campaigns.Stopped(r.Context()); err != nil {
		h.loadErr(r, "emergency stop", err, errs)
	}
	if h.cfg.Flags != nil {
		settings, users := h.cfg.Flags.Settings(flags.InApp)
		d.FlagOff = !settings.Enabled || settings.Percent == 0 && users == 0
	}
	if d.Devices, d.Accounts, err = h.cfg.Campaigns.Devices(r.Context()); err != nil {
		h.loadErr(r, "push devices", err, errs)
	}
	list, err := h.cfg.Campaigns.List(r.Context())
	if err != nil {
		h.loadErr(r, "campaigns", err, errs)
	}
	names, _ := h.segmentNames(r, errs)
	for _, c := range list {
		id := "?id=" + strconv.FormatInt(c.ID, 10)
		row := campaignRow{
			ID: c.ID, Revision: c.Revision, Name: c.Name, Kind: c.Category, When: campaignWhen(c.Definition),
			Audience: audienceWords(c.SegmentID, names), InApp: c.InApp, Push: c.Push, State: pill{c.Status, campaignStates[c.Status]}, Numbers: c.Numbers,
			Broken:  c.Err != nil,
			CanEdit: c.Status == campaign.StatusDraft || c.Status == campaign.StatusPaused,
			EditURL: campaignsPath + "/edit" + id, PreviewURL: campaignsPath + "/preview" + id, TestURL: campaignsPath + "/test" + id,
			CanStart: c.Status == campaign.StatusDraft || c.Status == campaign.StatusPaused, Resume: c.Status == campaign.StatusPaused,
			CanPause: c.Status == campaign.StatusRunning, CanEnd: c.Status != campaign.StatusEnded,
		}
		if c.Status != campaign.StatusDraft {
			row.ReportURL = campaignsPath + "/report" + id
		}
		d.Rows = append(d.Rows, row)
	}
	return d
}

func (h *Handler) campaigns(w http.ResponseWriter, r *http.Request) {
	var errs []string
	d := h.listData(r, &errs)
	d.Notice = campaignNotices[r.URL.Query().Get("done")]
	h.renderCampaigns(w, r, http.StatusOK, d, errs)
}

// refuseCampaign is the list with why nothing was done; in a dialog the message
// is shown above what was open.
func (h *Handler) refuseCampaign(w http.ResponseWriter, r *http.Request, status int, message string) {
	var errs []string
	d := h.listData(r, &errs)
	d.Message = message
	h.renderCampaigns(w, r, status, d, errs)
}

// storedCampaign reads the campaign of an id from a form or URL. false = it has
// answered.
func (h *Handler) storedCampaign(w http.ResponseWriter, r *http.Request, id string) (campaign.Campaign, bool) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err == nil {
		var c campaign.Campaign
		if c, err = h.cfg.Campaigns.Get(r.Context(), n); err == nil {
			return c, true
		}
		if !errors.Is(err, campaign.ErrNotFound) {
			h.campaignsFailed(w, r, err)
			return c, false
		}
	}
	http.Error(w, "no such campaign", http.StatusNotFound)
	return campaign.Campaign{}, false
}

// confirmCampaign shows step one of a write.
func (h *Handler) confirmCampaign(w http.ResponseWriter, r *http.Request, c *flagConfirm) {
	nonce, err := newNonce()
	if err != nil {
		h.campaignsFailed(w, r, err)
		return
	}
	c.Key = campaignsPath
	c.Fields = append(c.Fields, hiddenField{"nonce", nonce})
	h.renderCampaigns(w, r, http.StatusOK, campaignsData{Confirm: c}, nil)
}

// runCampaign does the confirmed work once per nonce and redirects to the list.
func (h *Handler) runCampaign(w http.ResponseWriter, r *http.Request, done string, work func(ctx context.Context) error, refused func(error) (int, string)) {
	nonce := r.PostFormValue("nonce")
	if !creditNonce.MatchString(nonce) {
		http.Error(w, "bad form, start again from the Campaigns page", http.StatusBadRequest)
		return
	}
	_, first, err := h.campaignRuns.do(r.Context(), nonce, func() (any, error) {
		// A double click cancels the first request: finish the work anyway.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Minute)
		defer cancel()
		err := work(ctx)
		if err == nil {
			h.cfg.Log.InfoContext(ctx, "admin: campaign "+done, "requestId", httpx.RequestIDFrom(ctx), "actor", h.cfg.Username, "campaignId", r.PostFormValue("id"))
		}
		return nil, err
	})
	if err != nil {
		if status, message := refused(err); status != 0 {
			h.refuseCampaign(w, r, status, message)
			return
		}
		h.campaignsFailed(w, r, err)
		return
	}
	if !first {
		done = "duplicate"
	}
	http.Redirect(w, r, campaignsPath+"?done="+done, http.StatusSeeOther)
}

// campaignRefusal explains the errors a person can act on; status 0 = not one.
func campaignRefusal(err error) (int, string) {
	var invalid campaign.ValidationError
	switch {
	case errors.Is(err, campaign.ErrStale):
		return http.StatusConflict, "Nothing was done: the campaign was changed after you opened it. Check it and try again."
	case errors.Is(err, campaign.ErrStatus):
		return http.StatusConflict, "Nothing was done: the campaign is no longer in a status where that is possible."
	case errors.Is(err, campaign.ErrTooLate):
		return http.StatusConflict, "Not started: the send time plus the expiry has passed. Edit the send time first."
	case errors.Is(err, campaign.ErrNotFound):
		return http.StatusNotFound, "Nothing was done: no such campaign."
	case errors.Is(err, campaign.ErrStopped):
		return http.StatusConflict, "Nothing was sent: the emergency stop is on."
	case errors.Is(err, campaign.ErrNotTestAccount):
		return http.StatusBadRequest, "Nothing was sent: that account is not a test account."
	case errors.Is(err, campaign.ErrNoDevice):
		return http.StatusConflict, "Nothing was sent: that account has no registered device to push to (sign in on the Android app with notifications on)."
	case errors.Is(err, campaign.ErrChannel):
		return http.StatusConflict, "Nothing was sent: the campaign does not have that channel."
	case errors.As(err, &invalid):
		return http.StatusConflict, "Nothing was done. " + invalid.Error()
	}
	return 0, ""
}

var campaignActions = map[string]struct{ Title, Note, Done string }{
	campaign.ActionStart: {"Start", "A behaviour campaign looks at events from the first start on; after a pause it catches up and drops what expired.", "started"},
	campaign.ActionPause: {"Pause", "Nothing is decided or delivered while paused.", "paused"},
	campaign.ActionEnd:   {"End", "This can not be undone. Waiting entries and messages are cancelled.", "ended"},
}

func (h *Handler) campaignStatus(w http.ResponseWriter, r *http.Request) {
	if !h.csrfForm(w, r) {
		return
	}
	a, ok := campaignActions[r.PostFormValue("do")]
	if !ok {
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	c, ok := h.storedCampaign(w, r, r.PostFormValue("id"))
	if !ok {
		return
	}
	var errs []string
	names, _ := h.segmentNames(r, &errs)
	h.confirmCampaign(w, r, &flagConfirm{
		Title: a.Title + " “" + c.Name + "”", Action: campaignsPath + "/status/apply", Note: a.Note,
		Changes: []appChange{{"Status", c.Status, map[string]string{campaign.ActionStart: campaign.StatusRunning,
			campaign.ActionPause: campaign.StatusPaused, campaign.ActionEnd: campaign.StatusEnded}[r.PostFormValue("do")]},
			{"Audience", "", audienceWords(c.SegmentID, names)}, {"When", "", campaignWhen(c.Definition)}},
		Fields: []hiddenField{{"id", strconv.FormatInt(c.ID, 10)}, {"revision", strconv.FormatInt(c.Revision, 10)}, {"do", r.PostFormValue("do")}},
	})
}

func (h *Handler) campaignStatusApply(w http.ResponseWriter, r *http.Request) {
	if !h.csrfForm(w, r) {
		return
	}
	action := r.PostFormValue("do")
	a, ok := campaignActions[action]
	id, revision, idsOK := postedIDs(r)
	if !ok || !idsOK {
		http.Error(w, "bad form, start again from the Campaigns page", http.StatusBadRequest)
		return
	}
	h.runCampaign(w, r, a.Done, func(ctx context.Context) error {
		return h.cfg.Campaigns.SetStatus(ctx, id, revision, action, h.cfg.Username)
	}, campaignRefusal)
}

func (h *Handler) campaignStop(w http.ResponseWriter, r *http.Request) {
	if !h.csrfForm(w, r) {
		return
	}
	to := r.PostFormValue("to")
	if !slices.Contains([]string{"on", "off"}, to) {
		http.Error(w, "unknown value", http.StatusBadRequest)
		return
	}
	c := &flagConfirm{Title: "Stop all campaigns", Action: campaignsPath + "/stop/apply",
		Changes: []appChange{{"Emergency stop", "off", "on"}},
		Note:    "Nothing is sent or delivered while it is on. Messages that are waiting now are cancelled for good.",
		Fields:  []hiddenField{{"to", to}}}
	if to == "off" {
		c.Title, c.Changes = "Release the emergency stop", []appChange{{"Emergency stop", "on", "off"}}
		c.Note = "Running campaigns go on. What became due meanwhile is sent if it has not expired; cancelled messages stay cancelled."
	}
	h.confirmCampaign(w, r, c)
}

func (h *Handler) campaignStopApply(w http.ResponseWriter, r *http.Request) {
	if !h.csrfForm(w, r) {
		return
	}
	to := r.PostFormValue("to")
	if to != "on" && to != "off" {
		http.Error(w, "unknown value", http.StatusBadRequest)
		return
	}
	done := map[string]string{"on": "stopped", "off": "released"}[to]
	h.runCampaign(w, r, done, func(ctx context.Context) error {
		return h.cfg.Campaigns.SetStopped(ctx, to == "on", h.cfg.Username)
	}, campaignRefusal)
}
