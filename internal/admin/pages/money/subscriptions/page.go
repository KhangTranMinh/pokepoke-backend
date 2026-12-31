// Package subscriptions lists the plans of the simulated payment and marks an
// account as test, in two steps (docs/design.md §13.7). An account is found by
// its exact email sent in a POST body, links carry the user id, and every link
// keeps the filters and the page.
package subscriptions

import (
	"context"
	"embed"
	"net/http"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

//go:embed *.html
var files embed.FS

// Subscriptions reads the plans and marks test accounts (implemented by
// *payment.Service).
type Subscriptions interface {
	Subscriptions(ctx context.Context, f db.SubscriptionFilter, limit, offset int) ([]db.AdminSubscription, int64, error)
	TestAccounts(ctx context.Context) ([]db.TestAccount, error)
	AccountPlan(ctx context.Context, userID string) (payment.AccountPlan, error)
	SetTestAccount(ctx context.Context, userID string, on bool, actor, requestID string) (bool, error)
}

// Accounts finds accounts (implemented by *account.Service).
type Accounts interface {
	User(ctx context.Context, id string) (db.User, bool, error)
	UserByEmail(ctx context.Context, email string) (db.User, bool, error)
}

// Deps is what the page needs.
type Deps struct {
	Subscriptions Subscriptions
	Accounts      Accounts
}

// Page is the Subscriptions page.
type Page struct {
	*sharedui.Screen
	svc      Subscriptions
	accounts Accounts
	runs     form.OnceRuns // one run per submitted test account form
}

// NewPage parses the templates of the page.
func NewPage(site *sharedui.Site, d Deps) (*Page, error) {
	screen, err := site.Screen("subscriptions", files, sharedui.Options{Columns: Columns()})
	if err != nil {
		return nil, err
	}
	return &Page{Screen: screen, svc: d.Subscriptions, accounts: d.Accounts}, nil
}

// Routes registers the routes of the page.
func (h *Page) Routes(handle sharedui.Handle) {
	handle("GET "+menu.PathSubscriptions, h.getPage)
	handle("POST "+menu.PathSubscriptions, h.postReview)
	handle("POST "+menu.PathSubscriptions+"/find", h.postFind)
	handle("POST "+menu.PathSubscriptions+"/apply", h.postApply)
}

type subRow struct {
	db.AdminSubscription
	User, URL       string
	State           widget.Pill
	Ends, Since     time.Time
	NextPlan, Cards string
}

type testAccountRow struct {
	User, URL, By string
	At            time.Time
}

type subFilterGroup struct {
	Name    string
	Options []table.Filter
}

type subscriptionsData struct {
	CSRF, Notice, EmailError string
	Confirm                  *form.Confirm
	View                     subView
	BackURL                  string
	Detail                   *subDetail
	Filters                  []subFilterGroup
	Rows                     []subRow
	Testers                  []testAccountRow
	Pager                    table.Pager
}

var subNotices = map[string]string{
	"saved":     "Saved. It applies from the next period and to plans bought from now on.",
	"duplicate": "Nothing was changed: the account already was so.",
}

func (h *Page) renderSubscriptions(w http.ResponseWriter, r *http.Request, status int, d subscriptionsData, errs []string) {
	d.CSRF = h.SessionCSRF(r)
	d.BackURL = d.View.list().url()
	h.Render(w, r, status, h.WithErrors(h.View(r, "subscriptions", d), errs))
}

func (h *Page) subscriptionsFailed(w http.ResponseWriter, r *http.Request, err error) {
	h.Log.ErrorContext(r.Context(), "admin: subscriptions failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	http.Error(w, "something failed, nothing was changed (see the log page)", http.StatusInternalServerError)
}

func (h *Page) renderSubscriptionList(w http.ResponseWriter, r *http.Request, status int, d subscriptionsData) {
	v := d.View
	var errs []string
	group := func(name string, current string, with func(subView, string) subView, options ...[2]string) {
		g := subFilterGroup{Name: name}
		for _, o := range options {
			to := with(v, o[1])
			to.Page = 1
			g.Options = append(g.Options, table.Filter{Name: o[0], URL: to.url(), Active: current == o[1]})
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
	rows, total, err := h.svc.Subscriptions(r.Context(), f, table.PageSize, (v.Page-1)*table.PageSize)
	if err != nil {
		h.LoadErr(r, "subscriptions", err, &errs)
	}
	for _, s := range rows {
		to := v
		to.UserID = s.UserID
		row := subRow{
			AdminSubscription: s, User: format.MaskEmail(s.Email), URL: to.url(), State: subscriptionPill(s.Status),
			Ends: format.MsTime(s.PeriodEnd), Since: format.MsTime(s.CreatedAt), NextPlan: s.NextPlanID,
		}
		if s.Status == payment.SubscriptionPastDue {
			row.Ends = format.MsTime(s.GraceEndsAt)
		}
		d.Rows = append(d.Rows, row)
	}
	to := v
	to.Page = 1 // newPager adds the page
	d.Pager = table.NewPager(menu.PathSubscriptions, to.values(), v.Page, total)
	testers, err := h.svc.TestAccounts(r.Context())
	if err != nil {
		h.LoadErr(r, "test accounts", err, &errs)
	}
	for _, t := range testers {
		to := v
		to.UserID = t.UserID
		d.Testers = append(d.Testers, testAccountRow{User: format.MaskEmail(t.Email), URL: to.url(), By: t.MarkedBy, At: format.MsTime(t.CreatedAt)})
	}
	h.renderSubscriptions(w, r, status, d, errs)
}

func (h *Page) getPage(w http.ResponseWriter, r *http.Request) {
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

// postFind turns an exact email into that account. The email stays in
// the request body.
func (h *Page) postFind(w http.ResponseWriter, r *http.Request) {
	if !h.CSRFForm(w, r) {
		return
	}
	v := newSubView(r.PostFormValue)
	u, found, err := h.accounts.UserByEmail(r.Context(), r.PostFormValue("email"))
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
