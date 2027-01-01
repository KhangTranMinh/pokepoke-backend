package rewards

import (
	"net/http"
	"strconv"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// rewardTarget checks the CSRF token and reads the reward of a form. false = it
// has answered.
func (h *Page) rewardTarget(w http.ResponseWriter, r *http.Request) (db.RewardStats, bool) {
	if !h.CSRFForm(w, r) {
		return db.RewardStats{}, false
	}
	return h.rewardByID(w, r, r.PostFormValue("id"))
}

// postEdit is both steps of changing name, rarity and price. It sets values,
// so repeating it is harmless.
func (h *Page) postEdit(apply bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s, ok := h.rewardTarget(w, r)
		if !ok {
			return
		}
		f, d, msg := typedDetails(r)
		if msg != "" {
			h.renderReward(w, r, http.StatusBadRequest, s, &f, rewardsData{Error: msg})
			return
		}
		var changes []widget.Change
		add := func(name, from, to string) {
			if from != to {
				changes = append(changes, widget.Change{Name: name, Old: from, New: to})
			}
		}
		price := strconv.FormatInt(d.Price, 10)
		add("Name", s.Name, d.Name)
		add("Rarity", s.Rarity, d.Rarity)
		add("Price", strconv.FormatInt(s.Price, 10), price)
		if len(changes) == 0 {
			h.renderReward(w, r, http.StatusOK, s, nil, rewardsData{Notice: "Nothing to change."})
			return
		}
		id := strconv.FormatInt(s.ID, 10)
		if !apply {
			h.renderRewards(w, r, http.StatusOK, rewardsData{Confirm: &form.Confirm{
				Title: "Change reward #" + id + " " + s.Name, Action: menu.PathRewards + "/edit/apply", Changes: changes,
				Note:   "The change applies at once. Who has another price on screen is asked to confirm it at checkout.",
				Fields: []form.Field{{Name: "id", Value: id}, {Name: "name", Value: d.Name}, {Name: "rarity", Value: d.Rarity}, {Name: "price", Value: price}},
			}}, nil)
			return
		}
		if err := h.shop.Update(r.Context(), s.ID, d); err != nil {
			h.rewardFailed(w, r, err)
			return
		}
		h.Log.InfoContext(r.Context(), "admin: reward changed", "requestId", httpx.RequestIDFrom(r.Context()), "actor", h.Actor(r.Context()),
			"rewardId", s.ID, "rarity", d.Rarity, "price", d.Price)
		redirectReward(w, r, s.ID, "saved")
	}
}

// postSwitch is both steps of switching a reward on or off.
func (h *Page) postSwitch(apply bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s, ok := h.rewardTarget(w, r)
		if !ok {
			return
		}
		to := r.PostFormValue("to")
		if to != "on" && to != "off" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if !apply {
			id := strconv.FormatInt(s.ID, 10)
			note := "The card appears in the shop at once."
			if to == "off" {
				note = "The card leaves the shop and cannot be redeemed. Users who have it keep it in their collection."
			}
			h.renderRewards(w, r, http.StatusOK, rewardsData{Confirm: &form.Confirm{
				Title: "Switch " + s.Name + " " + to, Action: menu.PathRewards + "/switch/apply",
				Changes: []widget.Change{{Name: "State", Old: rewardStatePill(s.Enabled).Text, New: to}},
				Note:    note, Fields: []form.Field{{Name: "id", Value: id}, {Name: "to", Value: to}},
			}}, nil)
			return
		}
		if err := h.shop.SetEnabled(r.Context(), s.ID, to == "on"); err != nil {
			h.rewardFailed(w, r, err)
			return
		}
		h.Log.InfoContext(r.Context(), "admin: reward switched", "requestId", httpx.RequestIDFrom(r.Context()), "actor", h.Actor(r.Context()), "rewardId", s.ID, "to", to)
		redirectReward(w, r, s.ID, "saved")
	}
}
