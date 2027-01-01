// Package journeys shows where users go (docs/design.md §13.8): the flow between
// screens and events, funnels, and the timeline and profile of one account. All
// of it is read with GET, the URL carrying the view and its filters; an account
// is found by its exact email sent in a POST body. In local and dev only, it
// also makes and removes demo data, each in two steps.
package journeys

import (
	"context"
	"embed"
	"html/template"
	"net/http"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

//go:embed *.html
var files embed.FS

const (
	viewFlow   = "flow"
	viewFunnel = "funnel"
	viewUser   = "user"

	demoTimeout = 2 * time.Minute
)

// Journeys runs the analyses (implemented by *journey.Service).
type Journeys interface {
	Flow(ctx context.Context, f journey.Filter, anchor string, reverse bool) (journey.FlowResult, error)
	Funnel(ctx context.Context, f journey.Filter, steps []string, window time.Duration) (journey.FunnelResult, error)
	Timeline(ctx context.Context, userID string, f journey.Filter, before *journey.Cursor) (journey.Timeline, error)
	Activity(ctx context.Context, userID string) (journey.Activity, error)
	DemoCounts(ctx context.Context) (journey.DemoData, error)
	GenerateDemo(ctx context.Context, users int) (journey.DemoData, error)
	RemoveDemo(ctx context.Context) error
}

// Credits reads a balance (implemented by *credit.Service).
type Credits interface {
	Account(ctx context.Context, userID string) (db.CreditAccount, bool, error)
}

// Accounts finds accounts (implemented by *account.Service).
type Accounts interface {
	User(ctx context.Context, id string) (db.User, bool, error)
	UserByEmail(ctx context.Context, email string) (db.User, bool, error)
}

// Plans reads the plan of an account (implemented by *payment.Service).
type Plans interface {
	AccountPlan(ctx context.Context, userID string) (payment.AccountPlan, error)
}

// Deps is what the page needs.
type Deps struct {
	Credits  Credits
	Journeys Journeys
	Accounts Accounts
	Plans    Plans
}

// Page is the Journeys page.
type Page struct {
	*sharedui.Screen
	credits  Credits
	svc      Journeys
	accounts Accounts
	plans    Plans
	runs     form.OnceRuns // one run per confirmed demo data form
}

// NewPage parses the templates of the page.
func NewPage(site *sharedui.Site, d Deps) (*Page, error) {
	screen, err := site.Screen("journeys", files, sharedui.Options{Columns: Columns(), Funcs: template.FuncMap{"steplabel": journey.Label}})
	if err != nil {
		return nil, err
	}
	return &Page{Screen: screen, svc: d.Journeys, credits: d.Credits, accounts: d.Accounts, plans: d.Plans}, nil
}

// Routes registers the routes of the page.
func (h *Page) Routes(handle sharedui.Handle) {
	handle("GET "+menu.PathJourneys, h.getPage)
	handle("POST "+menu.PathJourneys+"/find", h.postFind)
	// Not merely hidden elsewhere: in qa and prod these paths do not exist.
	if h.demoAllowed() {
		handle("POST "+menu.PathJourneys+"/demo", h.postDemoReview(false))
		handle("POST "+menu.PathJourneys+"/demo/apply", h.postDemoApply(false))
		handle("POST "+menu.PathJourneys+"/demo/remove", h.postDemoReview(true))
		handle("POST "+menu.PathJourneys+"/demo/remove/apply", h.postDemoApply(true))
	}
}

// demoAllowed: the demo data routes exist in local and dev only.
func (h *Page) demoAllowed() bool { return h.Env == "local" || h.Env == "dev" }

type journeyTab struct {
	Name, URL string
	Active    bool
}

type journeysData struct {
	CSRF, Notice, EmailError string
	Confirm                  *form.Confirm
	View                     journeyView
	Tabs                     []journeyTab
	Hidden                   []form.Field // the view without the filters, for the filter form
	Platforms, Datas         []form.Option
	Flow                     *flowView
	Starts, Directions       []form.Option
	Funnel                   *funnelView
	Windows                  []form.Option
	User                     userView
	Demo                     journey.DemoData
	DemoAllowed              bool
	DemoSizes                []int
}

var journeyNotices = map[string]string{
	"made":      "Demo data made. It is counted below and left out of the other pages.",
	"removed":   "Demo data removed.",
	"exists":    "Nothing was made: demo data already exists. Remove it first.",
	"duplicate": "This form had already been sent, so nothing was done a second time.",
	"busy":      "Demo data is being written right now. Nothing was done; try again in a minute.",
}

func (h *Page) journeysFailed(w http.ResponseWriter, r *http.Request, err error) {
	h.Log.ErrorContext(r.Context(), "admin: journeys failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	http.Error(w, "something failed (see the log page)", http.StatusInternalServerError)
}

func (h *Page) renderJourneys(w http.ResponseWriter, r *http.Request, status int, d journeysData) {
	v := d.View
	var errs []string
	d.CSRF, d.DemoAllowed, d.DemoSizes = h.SessionCSRF(r), h.demoAllowed(), journey.DemoSizes()
	for _, t := range [][2]string{{viewFlow, "Flow"}, {viewFunnel, "Funnel"}, {viewUser, "One user"}} {
		to := v
		to.View, to.Before = t[0], nil
		d.Tabs = append(d.Tabs, journeyTab{Name: t[1], URL: to.url(), Active: v.View == t[0]})
	}
	for _, f := range v.Fields() {
		switch f.Name {
		case "from", "to", "platform", "data", "before":
		default:
			d.Hidden = append(d.Hidden, f)
		}
	}
	d.Platforms = form.Choices(v.Filter.Platform, [2]string{"", "any"}, [2]string{"android", "Android"}, [2]string{"ios", "iOS"})
	d.Datas = form.Choices(v.Filter.Data, [2]string{"", "real and demo"}, [2]string{journey.DataReal, "real only"}, [2]string{journey.DataDemo, "demo only"})
	demo, err := h.svc.DemoCounts(r.Context())
	if err != nil {
		h.LoadErr(r, "demo data", err, &errs)
	}
	d.Demo = demo

	switch v.View {
	case viewFlow:
		d.Starts = form.Labelled(v.Start, "", journey.Steps(), journey.Label)
		dir := "next"
		if v.Reverse {
			dir = "back"
		}
		d.Directions = form.Choices(dir, [2]string{"next", "where they go next"}, [2]string{"back", "how they got there"})
		res, err := h.svc.Flow(r.Context(), v.Filter, v.Start, v.Reverse)
		if err != nil {
			h.LoadErr(r, "flow", err, &errs)
		} else {
			d.Flow = &flowView{FlowResult: res, Diagram: drawFlow(res.Flow)}
		}
	case viewFunnel:
		d.Funnel = h.funnelView(r, v, &errs)
		for _, w := range funnelWindows {
			d.Windows = append(d.Windows, form.Option{Value: w.Key, Label: w.Name, Selected: w.Key == v.Window.Key})
		}
	case viewUser:
		d.User = h.userView(r, v, &errs)
		if v.UserID != "" && d.User.Profile == nil && len(errs) == 0 {
			status, d.EmailError = http.StatusNotFound, "That account no longer exists."
		}
	}
	h.Render(w, r, status, h.WithErrors(h.View(r, "journeys", d), errs))
}

func (h *Page) getPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	h.renderJourneys(w, r, http.StatusOK, journeysData{View: newJourneyView(q, h.Clock.Now()), Notice: journeyNotices[q.Get("done")]})
}

// journeyForm reads the view a form was sent from. false = it has answered.
func (h *Page) journeyForm(w http.ResponseWriter, r *http.Request) (journeyView, bool) {
	if !h.CSRFForm(w, r) {
		return journeyView{}, false
	}
	return newJourneyView(r.PostForm, h.Clock.Now()), true
}

// postFind turns an exact email into that account's timeline. The email
// stays in the request body.
func (h *Page) postFind(w http.ResponseWriter, r *http.Request) {
	v, ok := h.journeyForm(w, r)
	if !ok {
		return
	}
	v.View, v.Before = viewUser, nil
	u, found, err := h.accounts.UserByEmail(r.Context(), r.PostFormValue("email"))
	if err != nil {
		h.journeysFailed(w, r, err)
		return
	}
	if !found {
		v.UserID = ""
		h.renderJourneys(w, r, http.StatusNotFound, journeysData{View: v, EmailError: "No account has exactly this email."})
		return
	}
	v.UserID = u.ID
	http.Redirect(w, r, v.url(), http.StatusSeeOther) //nolint:gosec // G710: a path of this dashboard, the values are encoded or checked above
}
