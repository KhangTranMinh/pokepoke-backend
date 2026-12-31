package subscriptions

import (
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

type subDetail struct {
	UserID, User                  string
	TestAccount                   bool
	Plan                          *db.Subscription
	State                         widget.Pill
	Start, End, GraceEnds         time.Time
	Renewals                      string
	Periods                       []subPeriod
	CreditURL, TransactionsURL    string
	CardURL                       string
	TestOn                        string // value of the switch button: "on" or "off"
	TestButton, TestAccountStatus string
}

type subPeriod struct {
	db.SubscriptionPeriod
	Start, End time.Time
}

// subAccount loads the account of v. false = it has answered.
func (h *Page) subAccount(w http.ResponseWriter, r *http.Request, userID string) (db.User, bool) {
	u, found, err := h.accounts.User(r.Context(), userID)
	if err != nil {
		h.subscriptionsFailed(w, r, err)
		return u, false
	}
	if !found {
		http.Error(w, "unknown user", http.StatusNotFound)
		return u, false
	}
	return u, true
}

func (h *Page) renderSubscriptionDetail(w http.ResponseWriter, r *http.Request, status int, u db.User, d subscriptionsData) {
	a, err := h.svc.AccountPlan(r.Context(), u.ID)
	if err != nil {
		h.subscriptionsFailed(w, r, err)
		return
	}
	out := &subDetail{
		UserID: u.ID, User: format.MaskEmail(u.Email), TestAccount: a.TestAccount,
		CreditURL:       menu.PathCredit + "?" + url.Values{"user": {u.ID}}.Encode(),
		TransactionsURL: menu.PathTransactions + "?" + url.Values{"user": {u.ID}}.Encode(),
		TestOn:          "on", TestButton: "Review: mark as test account", TestAccountStatus: "A normal account: real months and years.",
	}
	if a.TestAccount {
		out.TestOn, out.TestButton = "off", "Review: make a normal account"
		out.TestAccountStatus = "A test account: a month is 3 minutes, a year 10, the grace 1 minute, and it cancels itself after 6 renewals."
	}
	if a.Found {
		s := a.Sub
		out.Plan, out.State = &s, subscriptionPill(s.Status)
		out.Start, out.End = format.MsTime(s.PeriodStart), format.MsTime(s.PeriodEnd)
		if s.Status == payment.SubscriptionPastDue {
			out.GraceEnds = format.MsTime(s.GraceEndsAt)
		}
		if s.TestMode {
			out.Renewals = strconv.FormatInt(s.Renewals, 10) + " of " + strconv.Itoa(payment.TestRenewalLimit)
		} else {
			out.Renewals = strconv.FormatInt(s.Renewals, 10)
		}
		out.CardURL = menu.PathCards + "?id=" + strconv.FormatInt(s.CardID, 10)
	}
	for _, p := range a.Periods {
		out.Periods = append(out.Periods, subPeriod{SubscriptionPeriod: p, Start: format.MsTime(p.StartsAt), End: format.MsTime(p.EndsAt)})
	}
	d.Detail = out
	h.renderSubscriptions(w, r, status, d, nil)
}
