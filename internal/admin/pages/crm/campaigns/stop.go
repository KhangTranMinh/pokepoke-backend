package campaigns

// Dừng khẩn cấp mọi chiến dịch.

import (
	"context"
	"net/http"
	"slices"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
)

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
		return h.svc.SetStopped(ctx, to == "on", h.Actor(ctx))
	}, campaignRefusal)
}
