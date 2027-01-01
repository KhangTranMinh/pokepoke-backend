package journeys

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// postDemoReview is step one of making (users > 0) or removing demo data.
func (h *Page) postDemoReview(remove bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, ok := h.journeyForm(w, r)
		if !ok {
			return
		}
		users, ok := demoSize(w, r, remove)
		if !ok {
			return
		}
		nonce, err := form.NewNonce()
		if err != nil {
			h.journeysFailed(w, r, err)
			return
		}
		have, err := h.svc.DemoCounts(r.Context())
		if err != nil {
			h.journeysFailed(w, r, err)
			return
		}
		now := strconv.FormatInt(have.Users, 10)
		c := &form.Confirm{
			Key: v.url(), Title: "Make " + strconv.Itoa(users) + " demo accounts", Action: menu.PathJourneys + "/demo/apply",
			Changes: []widget.Change{{Name: "Demo accounts", Old: now, New: strconv.Itoa(users)}},
			Note:    "Invented accounts, devices and events of the last 30 days. They can not sign in and never get a push.",
			Fields:  append(v.Fields(), form.Field{Name: "users", Value: strconv.Itoa(users)}, form.Field{Name: "nonce", Value: nonce}),
		}
		if remove {
			c.Title, c.Action = "Remove all demo data", menu.PathJourneys+"/demo/remove/apply"
			c.Changes = []widget.Change{{Name: "Demo accounts", Old: now, New: "0"}, {Name: "Demo events", Old: strconv.FormatInt(have.Events, 10), New: "0"}}
			c.Note = "Deletes every demo account, device and event. Real data is not touched."
		}
		h.renderJourneys(w, r, http.StatusOK, journeysData{View: v, Confirm: c})
	}
}

// demoSize reads the number of accounts of a make form.
func demoSize(w http.ResponseWriter, r *http.Request, remove bool) (int, bool) {
	if remove {
		return 0, true
	}
	n, err := strconv.Atoi(r.PostFormValue("users"))
	if err != nil || !slices.Contains(journey.DemoSizes(), n) {
		http.Error(w, "unknown number of users", http.StatusBadRequest)
		return 0, false
	}
	return n, true
}

// postDemoApply is step two: the confirmed change, once.
func (h *Page) postDemoApply(remove bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, ok := h.journeyForm(w, r)
		if !ok {
			return
		}
		users, ok := demoSize(w, r, remove)
		if !ok {
			return
		}
		nonce := r.PostFormValue("nonce")
		if !form.ValidNonce(nonce) {
			http.Error(w, "bad form, start again from the Journeys page", http.StatusBadRequest)
			return
		}
		_, first, err := h.runs.Do(r.Context(), nonce, func() (any, error) {
			// A double click cancels the first request: finish the work anyway.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), demoTimeout)
			defer cancel()
			rid := httpx.RequestIDFrom(ctx)
			if remove {
				h.Log.InfoContext(ctx, "admin: removing demo data", "requestId", rid, "actor", h.Actor(ctx))
				return nil, h.svc.RemoveDemo(ctx)
			}
			h.Log.InfoContext(ctx, "admin: making demo data", "requestId", rid, "actor", h.Actor(ctx), "users", users)
			return h.svc.GenerateDemo(ctx, users)
		})
		done := "made"
		if remove {
			done = "removed"
		}
		switch {
		case errors.Is(err, journey.ErrDemoExists):
			done = "exists"
		case errors.Is(err, journey.ErrDemoBusy):
			done = "busy"
		case err != nil:
			h.journeysFailed(w, r, err)
			return
		}
		if !first {
			done = "duplicate"
		}
		http.Redirect(w, r, v.url("done", done), http.StatusSeeOther) //nolint:gosec // G710: a path of this dashboard, the values are encoded or checked above
	}
}
