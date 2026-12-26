package subscriptions

import (
	"net/url"
	"strconv"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/ui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/payment"
)

// subView is the filters and page of the list, and the account open.
type subView struct {
	UserID, Status, Plan, Test string // Test is "1" = test accounts only
	Page                       int    // from 1
}

func newSubView(get func(string) string) subView {
	page, _ := strconv.Atoi(get("page")) // missing or bad = first
	return subView{
		UserID: get("user"), Page: min(max(page, 1), 1_000_000),
		Status: ui.OneOf(get("status"), payment.SubscriptionActive, payment.SubscriptionCanceled, payment.SubscriptionPastDue, payment.SubscriptionExpired),
		Plan:   ui.OneOf(get("plan"), payment.PlanMonthly, payment.PlanYearly),
		Test:   ui.OneOf(get("test"), "1"),
	}
}

func (v subView) values() url.Values {
	q := url.Values{}
	for _, f := range v.fields() {
		if f.Value != "" {
			q.Set(f.Name, f.Value)
		}
	}
	return q
}

// url is this view, with extra key / value pairs.
func (v subView) url(extra ...string) string {
	q := v.values()
	for i := 0; i+1 < len(extra); i += 2 {
		q.Set(extra[i], extra[i+1])
	}
	if len(q) == 0 {
		return ui.PathSubscriptions
	}
	return ui.PathSubscriptions + "?" + q.Encode()
}

// fields is this view as the hidden fields of a form.
func (v subView) fields() []ui.Field {
	page := ""
	if v.Page > 1 {
		page = strconv.Itoa(v.Page)
	}
	return []ui.Field{{Name: "user", Value: v.UserID}, {Name: "status", Value: v.Status}, {Name: "plan", Value: v.Plan}, {Name: "test", Value: v.Test}, {Name: "page", Value: page}}
}

// list is the list this view belongs to, without the account.
func (v subView) list() subView {
	v.UserID = ""
	return v
}

func subscriptionPill(status string) ui.Pill {
	switch status {
	case payment.SubscriptionActive:
		return ui.Pill{Text: status, Tone: "ok"}
	case payment.SubscriptionCanceled:
		return ui.Pill{Text: status, Tone: "warn"}
	case payment.SubscriptionPastDue:
		return ui.Pill{Text: status, Tone: "bad"}
	}
	return ui.Pill{Text: status, Tone: "neutral"}
}
