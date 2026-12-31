package journeys

import (
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

type flowView struct {
	journey.FlowResult
	Diagram flowDiagram
}

type deviceRow struct {
	db.UserDevice
	Seen    time.Time
	ShortID string
	Push    string
}

type profile struct {
	User             db.User
	Email            string // masked
	Created          time.Time
	Plan, PlanState  string
	Balance          string
	TestAccount      bool
	LastOpen         time.Time
	Devices          []deviceRow
	CanPush          string
	CreditURL        string
	TransactionsURL  string
	SubscriptionsURL string
}

type userView struct {
	Profile *profile
	Visits  []journey.Visit
	Older   string
	Newest  string // "" = already on the newest page
}

// userView loads the profile and one page of the timeline of v.UserID. A nil
// profile with no error = no such account.
func (h *Page) userView(r *http.Request, v journeyView, errs *[]string) userView {
	var out userView
	if v.UserID == "" {
		return out
	}
	ctx := r.Context()
	u, found, err := h.accounts.User(ctx, v.UserID)
	if err != nil {
		h.LoadErr(r, "account", err, errs)
	}
	if !found {
		return out
	}
	query := url.Values{"user": {u.ID}}.Encode()
	p := &profile{
		User: u, Email: format.MaskEmail(u.Email), Created: format.MsTime(u.CreatedAt), Plan: "none", Balance: "no credit account yet",
		CreditURL: menu.PathCredit + "?" + query, TransactionsURL: menu.PathTransactions + "?" + query, SubscriptionsURL: menu.PathSubscriptions + "?" + query,
	}
	if plan, err := h.plans.AccountPlan(ctx, u.ID); err != nil {
		h.LoadErr(r, "plan", err, errs)
	} else {
		p.TestAccount = plan.TestAccount
		if plan.Found {
			p.Plan, p.PlanState = plan.Sub.PlanID, plan.Sub.Status
		}
	}
	if account, ok, err := h.accounts.Account(ctx, u.ID); err != nil {
		h.LoadErr(r, "credit", err, errs)
	} else if ok {
		p.Balance = strconv.FormatInt(account.Balance, 10)
	}
	activity, err := h.svc.Activity(ctx, u.ID)
	if err != nil {
		h.LoadErr(r, "devices", err, errs)
	}
	p.LastOpen = activity.LastOpen
	android, on := false, false
	for _, dev := range activity.Devices {
		row := deviceRow{UserDevice: dev, Seen: format.MsTime(dev.LastSeenAt), ShortID: format.ShortID(dev.InstallationID), Push: "Not available"}
		if dev.Platform == "android" {
			android = true
			row.Push = "off"
			if dev.PushEnabled {
				row.Push, on = "on", true
			}
		}
		p.Devices = append(p.Devices, row)
	}
	switch {
	case u.Demo:
		p.CanPush = "never (demo account)"
	case on:
		p.CanPush = "yes, notifications are on for an Android device"
	case android:
		p.CanPush = "no, notifications are off"
	case len(activity.Devices) > 0:
		p.CanPush = "Not available (iOS only)"
	default:
		p.CanPush = "unknown, no device has reported"
	}
	out.Profile = p

	t, err := h.svc.Timeline(ctx, u.ID, v.Filter, v.Before)
	if err != nil {
		h.LoadErr(r, "timeline", err, errs)
	}
	out.Visits = t.Visits
	if t.Older != nil {
		to := v
		to.Before = t.Older
		out.Older = to.url()
	}
	if v.Before != nil {
		to := v
		to.Before = nil
		out.Newest = to.url()
	}
	return out
}
