package campaigns

// Hai bước của mọi thao tác ghi (xem lại, rồi làm một lần), và câu báo khi bị từ chối.

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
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
			h.Log.InfoContext(ctx, "admin: campaign "+done, "requestId", httpx.RequestIDFrom(ctx), "actor", h.Actor(ctx), "campaignId", r.PostFormValue("id"))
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
