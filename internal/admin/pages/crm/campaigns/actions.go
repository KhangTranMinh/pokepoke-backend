package campaigns

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/campaign"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// refuseCampaign is the list with why nothing was done; in a dialog the message
// is shown above what was open.
func (h *Page) refuseCampaign(w http.ResponseWriter, r *http.Request, status int, message string) {
	var errs []string
	d := h.listData(r, &errs)
	d.Message = message
	h.renderCampaigns(w, r, status, d, errs)
}

// storedCampaign reads the campaign of an id from a form or URL. false = it has
// answered.
func (h *Page) storedCampaign(w http.ResponseWriter, r *http.Request, id string) (campaign.Campaign, bool) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err == nil {
		var c campaign.Campaign
		if c, err = h.svc.Get(r.Context(), n); err == nil {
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
func (h *Page) confirmCampaign(w http.ResponseWriter, r *http.Request, c *form.Confirm) {
	nonce, err := form.NewNonce()
	if err != nil {
		h.campaignsFailed(w, r, err)
		return
	}
	c.Key = menu.PathCampaigns
	c.Fields = append(c.Fields, form.Field{Name: "nonce", Value: nonce})
	h.renderCampaigns(w, r, http.StatusOK, campaignsData{Confirm: c}, nil)
}

// runCampaign does the confirmed work once per nonce and redirects to the list.
func (h *Page) runCampaign(w http.ResponseWriter, r *http.Request, done string, work func(ctx context.Context) error, refused func(error) (int, string)) {
	nonce := r.PostFormValue("nonce")
	if !form.ValidNonce(nonce) {
		http.Error(w, "bad form, start again from the Campaigns page", http.StatusBadRequest)
		return
	}
	_, first, err := h.runs.Do(r.Context(), nonce, func() (any, error) {
		// A double click cancels the first request: finish the work anyway.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Minute)
		defer cancel()
		err := work(ctx)
		if err == nil {
			h.Log.InfoContext(ctx, "admin: campaign "+done, "requestId", httpx.RequestIDFrom(ctx), "actor", h.Username, "campaignId", r.PostFormValue("id"))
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
	http.Redirect(w, r, menu.PathCampaigns+"?done="+done, http.StatusSeeOther)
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

func (h *Page) postStatusReview(w http.ResponseWriter, r *http.Request) {
	if !h.CSRFForm(w, r) {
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
	h.confirmCampaign(w, r, &form.Confirm{
		Title: a.Title + " “" + c.Name + "”", Action: menu.PathCampaigns + "/status/apply", Note: a.Note,
		Changes: []widget.Change{{Name: "Status", Old: c.Status, New: map[string]string{campaign.ActionStart: campaign.StatusRunning,
			campaign.ActionPause: campaign.StatusPaused, campaign.ActionEnd: campaign.StatusEnded}[r.PostFormValue("do")]},
			{Name: "Audience", Old: "", New: audienceWords(c.SegmentID, names)}, {Name: "When", Old: "", New: campaignWhen(c.Definition)}},
		Fields: []form.Field{{Name: "id", Value: strconv.FormatInt(c.ID, 10)}, {Name: "revision", Value: strconv.FormatInt(c.Revision, 10)}, {Name: "do", Value: r.PostFormValue("do")}},
	})
}

func (h *Page) postStatusApply(w http.ResponseWriter, r *http.Request) {
	if !h.CSRFForm(w, r) {
		return
	}
	action := r.PostFormValue("do")
	a, ok := campaignActions[action]
	id, revision, idsOK := form.PostedIDs(r)
	if !ok || !idsOK {
		http.Error(w, "bad form, start again from the Campaigns page", http.StatusBadRequest)
		return
	}
	h.runCampaign(w, r, a.Done, func(ctx context.Context) error {
		return h.svc.SetStatus(ctx, id, revision, action, h.Username)
	}, campaignRefusal)
}

func (h *Page) postStopReview(w http.ResponseWriter, r *http.Request) {
	if !h.CSRFForm(w, r) {
		return
	}
	to := r.PostFormValue("to")
	if !slices.Contains([]string{"on", "off"}, to) {
		http.Error(w, "unknown value", http.StatusBadRequest)
		return
	}
	c := &form.Confirm{Title: "Stop all campaigns", Action: menu.PathCampaigns + "/stop/apply",
		Changes: []widget.Change{{Name: "Emergency stop", Old: "off", New: "on"}},
		Note:    "Nothing is sent or delivered while it is on. Messages that are waiting now are cancelled for good.",
		Fields:  []form.Field{{Name: "to", Value: to}}}
	if to == "off" {
		c.Title, c.Changes = "Release the emergency stop", []widget.Change{{Name: "Emergency stop", Old: "on", New: "off"}}
		c.Note = "Running campaigns go on. What became due meanwhile is sent if it has not expired; cancelled messages stay cancelled."
	}
	h.confirmCampaign(w, r, c)
}

func (h *Page) postStopApply(w http.ResponseWriter, r *http.Request) {
	if !h.CSRFForm(w, r) {
		return
	}
	to := r.PostFormValue("to")
	if to != "on" && to != "off" {
		http.Error(w, "unknown value", http.StatusBadRequest)
		return
	}
	done := map[string]string{"on": "stopped", "off": "released"}[to]
	h.runCampaign(w, r, done, func(ctx context.Context) error {
		return h.svc.SetStopped(ctx, to == "on", h.Username)
	}, campaignRefusal)
}
