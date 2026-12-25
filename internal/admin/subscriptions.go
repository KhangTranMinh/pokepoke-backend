package admin

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// The Subscriptions page lists the plans of the simulated payment and marks an
// account as test, in two steps (docs/plan.md §13.7). An account is found by
// its exact email sent in a POST body, links carry the user id, and every link
// keeps the filters and the page.

const subscriptionsPath = "/admin/subscriptions"

// Subscriptions reads the plans and marks test accounts (implemented by
// *payment.Service).
type Subscriptions interface {
	Subscriptions(ctx context.Context, f db.SubscriptionFilter, limit, offset int) ([]db.AdminSubscription, int64, error)
	TestAccounts(ctx context.Context) ([]db.TestAccount, error)
	AccountPlan(ctx context.Context, userID string) (payment.AccountPlan, error)
	SetTestAccount(ctx context.Context, userID string, on bool, actor, requestID string) (bool, error)
}

// subView is the filters and page of the list, and the account open.
type subView struct {
	UserID, Status, Plan, Test string // Test is "1" = test accounts only
	Page                       int    // from 1
}

func newSubView(get func(string) string) subView {
	page, _ := strconv.Atoi(get("page")) // missing or bad = first
	return subView{
		UserID: get("user"), Page: min(max(page, 1), 1_000_000),
		Status: oneOf(get("status"), payment.SubscriptionActive, payment.SubscriptionCanceled, payment.SubscriptionPastDue, payment.SubscriptionExpired),
		Plan:   oneOf(get("plan"), payment.PlanMonthly, payment.PlanYearly),
		Test:   oneOf(get("test"), "1"),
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
		return subscriptionsPath
	}
	return subscriptionsPath + "?" + q.Encode()
}

// fields is this view as the hidden fields of a form.
func (v subView) fields() []hiddenField {
	page := ""
	if v.Page > 1 {
		page = strconv.Itoa(v.Page)
	}
	return []hiddenField{{"user", v.UserID}, {"status", v.Status}, {"plan", v.Plan}, {"test", v.Test}, {"page", page}}
}

// list is the list this view belongs to, without the account.
func (v subView) list() subView {
	v.UserID = ""
	return v
}

func subscriptionPill(status string) pill {
	switch status {
	case payment.SubscriptionActive:
		return pill{status, "ok"}
	case payment.SubscriptionCanceled:
		return pill{status, "warn"}
	case payment.SubscriptionPastDue:
		return pill{status, "bad"}
	}
	return pill{status, "neutral"}
}

type subRow struct {
	db.AdminSubscription
	User, URL       string
	State           pill
	Ends, Since     time.Time
	NextPlan, Cards string
}

type subDetail struct {
	UserID, User                  string
	TestAccount                   bool
	Plan                          *db.Subscription
	State                         pill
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

type testAccountRow struct {
	User, URL, By string
	At            time.Time
}

type subFilterGroup struct {
	Name    string
	Options []txFilter
}

type subscriptionsData struct {
	CSRF, Notice, EmailError string
	Confirm                  *flagConfirm
	View                     subView
	BackURL                  string
	Detail                   *subDetail
	Filters                  []subFilterGroup
	Rows                     []subRow
	Testers                  []testAccountRow
	Pager                    pager
}

var subNotices = map[string]string{
	"saved":     "Saved. It applies from the next period and to plans bought from now on.",
	"duplicate": "Nothing was changed: the account already was so.",
}

func (h *Handler) renderSubscriptions(w http.ResponseWriter, r *http.Request, status int, d subscriptionsData, errs []string) {
	d.CSRF = h.sessionCSRF(r)
	d.BackURL = d.View.list().url()
	h.render(w, r, status, "subscriptions", h.withErrors(h.page(r, "subscriptions", d), errs))
}

func (h *Handler) subscriptionsFailed(w http.ResponseWriter, r *http.Request, err error) {
	h.cfg.Log.ErrorContext(r.Context(), "admin: subscriptions failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	http.Error(w, "something failed, nothing was changed (see the log page)", http.StatusInternalServerError)
}

func (h *Handler) renderSubscriptionList(w http.ResponseWriter, r *http.Request, status int, d subscriptionsData) {
	v := d.View
	var errs []string
	group := func(name string, current string, with func(subView, string) subView, options ...[2]string) {
		g := subFilterGroup{Name: name}
		for _, o := range options {
			to := with(v, o[1])
			to.Page = 1
			g.Options = append(g.Options, txFilter{Name: o[0], URL: to.url(), Active: current == o[1]})
		}
		d.Filters = append(d.Filters, g)
	}
	group("Status", v.Status, func(v subView, s string) subView { v.Status = s; return v },
		[2]string{"All", ""}, [2]string{"Active", payment.SubscriptionActive}, [2]string{"Canceled", payment.SubscriptionCanceled},
		[2]string{"Past due", payment.SubscriptionPastDue}, [2]string{"Expired", payment.SubscriptionExpired})
	group("Plan", v.Plan, func(v subView, s string) subView { v.Plan = s; return v },
		[2]string{"All", ""}, [2]string{"Monthly", payment.PlanMonthly}, [2]string{"Yearly", payment.PlanYearly})
	group("Accounts", v.Test, func(v subView, s string) subView { v.Test = s; return v },
		[2]string{"All", ""}, [2]string{"Test only", "1"})

	f := db.SubscriptionFilter{Status: v.Status, PlanID: v.Plan, TestOnly: v.Test == "1"}
	rows, total, err := h.cfg.Subscriptions.Subscriptions(r.Context(), f, PageSize, (v.Page-1)*PageSize)
	if err != nil {
		h.loadErr(r, "subscriptions", err, &errs)
	}
	for _, s := range rows {
		to := v
		to.UserID = s.UserID
		row := subRow{
			AdminSubscription: s, User: maskEmail(s.Email), URL: to.url(), State: subscriptionPill(s.Status),
			Ends: msTime(s.PeriodEnd), Since: msTime(s.CreatedAt), NextPlan: s.NextPlanID,
		}
		if s.Status == payment.SubscriptionPastDue {
			row.Ends = msTime(s.GraceEndsAt)
		}
		d.Rows = append(d.Rows, row)
	}
	to := v
	to.Page = 1 // newPager adds the page
	d.Pager = newPager(subscriptionsPath, to.values(), v.Page, total)
	testers, err := h.cfg.Subscriptions.TestAccounts(r.Context())
	if err != nil {
		h.loadErr(r, "test accounts", err, &errs)
	}
	for _, t := range testers {
		to := v
		to.UserID = t.UserID
		d.Testers = append(d.Testers, testAccountRow{User: maskEmail(t.Email), URL: to.url(), By: t.MarkedBy, At: msTime(t.CreatedAt)})
	}
	h.renderSubscriptions(w, r, status, d, errs)
}

// subAccount loads the account of v. false = it has answered.
func (h *Handler) subAccount(w http.ResponseWriter, r *http.Request, userID string) (db.User, bool) {
	u, found, err := h.cfg.Credits.User(r.Context(), userID)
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

func (h *Handler) renderSubscriptionDetail(w http.ResponseWriter, r *http.Request, status int, u db.User, d subscriptionsData) {
	a, err := h.cfg.Subscriptions.AccountPlan(r.Context(), u.ID)
	if err != nil {
		h.subscriptionsFailed(w, r, err)
		return
	}
	out := &subDetail{
		UserID: u.ID, User: maskEmail(u.Email), TestAccount: a.TestAccount,
		CreditURL:       creditPath + "?" + url.Values{"user": {u.ID}}.Encode(),
		TransactionsURL: transactionsPath + "?" + url.Values{"user": {u.ID}}.Encode(),
		TestOn:          "on", TestButton: "Review: mark as test account", TestAccountStatus: "A normal account: real months and years.",
	}
	if a.TestAccount {
		out.TestOn, out.TestButton = "off", "Review: make a normal account"
		out.TestAccountStatus = "A test account: a month is 3 minutes, a year 10, the grace 1 minute, and it cancels itself after 6 renewals."
	}
	if a.Found {
		s := a.Sub
		out.Plan, out.State = &s, subscriptionPill(s.Status)
		out.Start, out.End = msTime(s.PeriodStart), msTime(s.PeriodEnd)
		if s.Status == payment.SubscriptionPastDue {
			out.GraceEnds = msTime(s.GraceEndsAt)
		}
		if s.TestMode {
			out.Renewals = strconv.FormatInt(s.Renewals, 10) + " of " + strconv.Itoa(payment.TestRenewalLimit)
		} else {
			out.Renewals = strconv.FormatInt(s.Renewals, 10)
		}
		out.CardURL = cardsPath + "?id=" + strconv.FormatInt(s.CardID, 10)
	}
	for _, p := range a.Periods {
		out.Periods = append(out.Periods, subPeriod{SubscriptionPeriod: p, Start: msTime(p.StartsAt), End: msTime(p.EndsAt)})
	}
	d.Detail = out
	h.renderSubscriptions(w, r, status, d, nil)
}

func (h *Handler) subscriptions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	v := newSubView(q.Get)
	if v.UserID == "" {
		h.renderSubscriptionList(w, r, http.StatusOK, subscriptionsData{View: v})
		return
	}
	if u, ok := h.subAccount(w, r, v.UserID); ok {
		h.renderSubscriptionDetail(w, r, http.StatusOK, u, subscriptionsData{View: v, Notice: subNotices[q.Get("done")]})
	}
}

// subscriptionsFind turns an exact email into that account. The email stays in
// the request body.
func (h *Handler) subscriptionsFind(w http.ResponseWriter, r *http.Request) {
	if !h.csrfForm(w, r) {
		return
	}
	v := newSubView(r.PostFormValue)
	u, found, err := h.cfg.Credits.UserByEmail(r.Context(), r.PostFormValue("email"))
	if err != nil {
		h.subscriptionsFailed(w, r, err)
		return
	}
	if !found {
		h.renderSubscriptionList(w, r, http.StatusNotFound, subscriptionsData{View: v.list(), EmailError: "No account has exactly this email."})
		return
	}
	v.UserID = u.ID
	http.Redirect(w, r, v.url(), http.StatusSeeOther)
}

// testForm reads a step of the test switch. false = it has answered.
func (h *Handler) testForm(w http.ResponseWriter, r *http.Request) (u db.User, v subView, on, ok bool) {
	if !h.csrfForm(w, r) {
		return u, v, false, false
	}
	v = newSubView(r.PostFormValue)
	value := oneOf(r.PostFormValue("value"), "on", "off")
	if value == "" {
		http.Error(w, "unknown value", http.StatusBadRequest)
		return u, v, false, false
	}
	u, ok = h.subAccount(w, r, v.UserID)
	return u, v, value == "on", ok
}

// testReview is step one: what will happen; nothing is written.
func (h *Handler) testReview(w http.ResponseWriter, r *http.Request) {
	u, v, on, ok := h.testForm(w, r)
	if !ok {
		return
	}
	nonce, err := newNonce()
	if err != nil {
		h.subscriptionsFailed(w, r, err)
		return
	}
	title, now, next, value := "Mark "+maskEmail(u.Email)+" as a test account", "normal", "test", "on"
	if !on {
		title, now, next, value = "Make "+maskEmail(u.Email)+" a normal account", "test", "normal", "off"
	}
	a, err := h.cfg.Subscriptions.AccountPlan(r.Context(), u.ID)
	if err != nil {
		h.subscriptionsFailed(w, r, err)
		return
	}
	if a.TestAccount == on {
		h.renderSubscriptionDetail(w, r, http.StatusOK, u, subscriptionsData{View: v, Notice: subNotices["duplicate"]})
		return
	}
	note := "Plans bought from now on follow this. A running period keeps its end; the next one follows it."
	h.renderSubscriptions(w, r, http.StatusOK, subscriptionsData{View: v, Confirm: &flagConfirm{
		Title: title, Action: subscriptionsPath + "/apply", Key: v.url(), // of the Cancel button
		Changes: []appChange{{"Account", now, next}},
		Note:    note,
		Fields:  append(v.fields(), hiddenField{"value", value}, hiddenField{"nonce", nonce}),
	}}, nil)
}

// testApply is step two: the confirmed switch.
func (h *Handler) testApply(w http.ResponseWriter, r *http.Request) {
	u, v, on, ok := h.testForm(w, r)
	if !ok {
		return
	}
	nonce := r.PostFormValue("nonce")
	if !creditNonce.MatchString(nonce) {
		http.Error(w, "bad form, start again from the account page", http.StatusBadRequest)
		return
	}
	res, first, err := h.testRuns.do(r.Context(), u.ID+":"+nonce, func() (any, error) {
		ctx := context.WithoutCancel(r.Context()) // a double click cancels the first request
		return h.cfg.Subscriptions.SetTestAccount(ctx, u.ID, on, h.cfg.Username, httpx.RequestIDFrom(ctx))
	})
	if err != nil {
		h.subscriptionsFailed(w, r, err)
		return
	}
	done := "saved"
	if changed, _ := res.(bool); !first || !changed {
		done = "duplicate"
	}
	http.Redirect(w, r, v.url("done", done), http.StatusSeeOther)
}
