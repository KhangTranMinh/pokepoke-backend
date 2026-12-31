package subscriptions

import (
	"net/url"
	"strconv"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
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
		Status: table.OneOf(get("status"), payment.SubscriptionActive, payment.SubscriptionCanceled, payment.SubscriptionPastDue, payment.SubscriptionExpired),
		Plan:   table.OneOf(get("plan"), payment.PlanMonthly, payment.PlanYearly),
		Test:   table.OneOf(get("test"), "1"),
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
		return menu.PathSubscriptions
	}
	return menu.PathSubscriptions + "?" + q.Encode()
}

// fields is this view as the hidden fields of a form.
func (v subView) fields() []form.Field {
	page := ""
	if v.Page > 1 {
		page = strconv.Itoa(v.Page)
	}
	return []form.Field{{Name: "user", Value: v.UserID}, {Name: "status", Value: v.Status}, {Name: "plan", Value: v.Plan}, {Name: "test", Value: v.Test}, {Name: "page", Value: page}}
}

// list is the list this view belongs to, without the account.
func (v subView) list() subView {
	v.UserID = ""
	return v
}

func subscriptionPill(status string) widget.Pill {
	switch status {
	case payment.SubscriptionActive:
		return widget.Pill{Text: status, Tone: "ok"}
	case payment.SubscriptionCanceled:
		return widget.Pill{Text: status, Tone: "warn"}
	case payment.SubscriptionPastDue:
		return widget.Pill{Text: status, Tone: "bad"}
	}
	return widget.Pill{Text: status, Tone: "neutral"}
}
