package campaigns

// Chạy, tạm dừng, kết thúc một chiến dịch.

import (
	"context"
	"net/http"
	"strconv"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/campaign"
)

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
		return h.svc.SetStatus(ctx, id, revision, action, h.Actor(ctx))
	}, campaignRefusal)
}
