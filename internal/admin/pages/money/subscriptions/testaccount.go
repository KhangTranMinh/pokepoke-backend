package subscriptions

import (
	"context"
	"net/http"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// testForm reads a step of the test switch. false = it has answered.
func (h *Page) testForm(w http.ResponseWriter, r *http.Request) (u db.User, v subView, on, ok bool) {
	if !h.CSRFForm(w, r) {
		return u, v, false, false
	}
	v = newSubView(r.PostFormValue)
	value := table.OneOf(r.PostFormValue("value"), "on", "off")
	if value == "" {
		http.Error(w, "unknown value", http.StatusBadRequest)
		return u, v, false, false
	}
	u, ok = h.subAccount(w, r, v.UserID)
	return u, v, value == "on", ok
}

// postReview is step one: what will happen; nothing is written.
func (h *Page) postReview(w http.ResponseWriter, r *http.Request) {
	u, v, on, ok := h.testForm(w, r)
	if !ok {
		return
	}
	nonce, err := form.NewNonce()
	if err != nil {
		h.subscriptionsFailed(w, r, err)
		return
	}
	title, now, next, value := "Mark "+format.MaskEmail(u.Email)+" as a test account", "normal", "test", "on"
	if !on {
		title, now, next, value = "Make "+format.MaskEmail(u.Email)+" a normal account", "test", "normal", "off"
	}
	a, err := h.svc.AccountPlan(r.Context(), u.ID)
	if err != nil {
		h.subscriptionsFailed(w, r, err)
		return
	}
	if a.TestAccount == on {
		h.renderSubscriptionDetail(w, r, http.StatusOK, u, subscriptionsData{View: v, Notice: subNotices["duplicate"]})
		return
	}
	note := "Plans bought from now on follow this. A running period keeps its end; the next one follows it."
	h.renderSubscriptions(w, r, http.StatusOK, subscriptionsData{View: v, Confirm: &form.Confirm{
		Title: title, Action: menu.PathSubscriptions + "/apply", Key: v.url(), // of the Cancel button
		Changes: []widget.Change{{Name: "Account", Old: now, New: next}},
		Note:    note,
		Fields:  append(v.fields(), form.Field{Name: "value", Value: value}, form.Field{Name: "nonce", Value: nonce}),
	}}, nil)
}

// postApply is step two: the confirmed switch.
func (h *Page) postApply(w http.ResponseWriter, r *http.Request) {
	u, v, on, ok := h.testForm(w, r)
	if !ok {
		return
	}
	nonce := r.PostFormValue("nonce")
	if !form.ValidNonce(nonce) {
		http.Error(w, "bad form, start again from the account page", http.StatusBadRequest)
		return
	}
	res, first, err := h.runs.Do(r.Context(), u.ID+":"+nonce, func() (any, error) {
		ctx := context.WithoutCancel(r.Context()) // a double click cancels the first request
		return h.svc.SetTestAccount(ctx, u.ID, on, h.Actor(ctx), httpx.RequestIDFrom(ctx))
	})
	if err != nil {
		h.subscriptionsFailed(w, r, err)
		return
	}
	done := "saved"
	if changed, _ := res.(bool); !first || !changed {
		done = "duplicate"
	}
	http.Redirect(w, r, v.url("done", done), http.StatusSeeOther) //nolint:gosec // G710: a path of this dashboard, the values are encoded or checked above
}
