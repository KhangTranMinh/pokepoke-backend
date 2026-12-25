package admin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/segment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// The Journeys page shows where users go (docs/plan.md §13.8): the flow between
// screens and events, funnels, and the timeline and profile of one account. All
// of it is read with GET, the URL carrying the view and its filters; an account
// is found by its exact email sent in a POST body. In local and dev only, it
// also makes and removes demo data, each in two steps.

const (
	journeysPath = "/admin/journeys"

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

// demoAllowed: the demo data routes exist in local and dev only.
func (h *Handler) demoAllowed() bool { return h.cfg.Env == "local" || h.cfg.Env == "dev" }

type funnelWindow struct {
	Key, Name string
	Length    time.Duration
}

var funnelWindows = []funnelWindow{
	{"1h", "1 hour", time.Hour}, {"1d", "1 day", 24 * time.Hour}, {"7d", "7 days", 7 * 24 * time.Hour}, {"30d", "30 days", 30 * 24 * time.Hour},
}

// journeyView is everything the URL says: the view, the filters and the place
// in it. Links and forms keep all of it.
type journeyView struct {
	View    string
	Filter  journey.Filter
	Start   string // flow: the chosen step
	Reverse bool
	Steps   []string // funnel
	Window  funnelWindow
	UserID  string
	Before  *journey.Cursor // timeline
}

func newJourneyView(q url.Values, now time.Time) journeyView {
	v := journeyView{
		View:    oneOf(q.Get("view"), viewFlow, viewFunnel, viewUser),
		Filter:  journey.NewFilter(q.Get, now),
		Start:   oneOf(q.Get("start"), journey.Steps()...),
		Reverse: q.Get("dir") == "back",
		Window:  funnelWindows[2],
		UserID:  q.Get("user"),
	}
	if v.View == "" {
		v.View = viewFlow
	}
	if v.Start == "" {
		v.Start = "app_opened"
	}
	for _, s := range q["s"] {
		if len(v.Steps) < journey.FunnelMaxSteps && slices.Contains(journey.Steps(), s) {
			v.Steps = append(v.Steps, s)
		}
	}
	if len(v.Steps) == 0 {
		v.Steps = journey.ReadyFunnels()[0].Steps
	}
	for _, w := range funnelWindows {
		if w.Key == q.Get("window") {
			v.Window = w
		}
	}
	if at, id, ok := strings.Cut(q.Get("before"), "."); ok && len(id) <= 64 {
		if n, err := strconv.ParseInt(at, 10, 64); err == nil && n > 0 {
			v.Before = &journey.Cursor{At: n, ID: id}
		}
	}
	return v
}

// Fields is the view as name / value pairs, for the URL and hidden inputs.
func (v journeyView) Fields() []hiddenField {
	out := []hiddenField{{"view", v.View}, {"from", v.Filter.From}, {"to", v.Filter.To}}
	add := func(name, value string) {
		if value != "" {
			out = append(out, hiddenField{name, value})
		}
	}
	add("platform", v.Filter.Platform)
	add("data", v.Filter.Data)
	switch v.View {
	case viewFlow:
		add("start", v.Start)
		if v.Reverse {
			add("dir", "back")
		}
	case viewFunnel:
		for _, s := range v.Steps {
			add("s", s)
		}
		add("window", v.Window.Key)
	case viewUser:
		add("user", v.UserID)
		if v.Before != nil {
			add("before", strconv.FormatInt(v.Before.At, 10)+"."+v.Before.ID)
		}
	}
	return out
}

func (v journeyView) url(extra ...string) string {
	q := url.Values{}
	for _, f := range v.Fields() {
		q.Add(f.Name, f.Value)
	}
	for i := 0; i+1 < len(extra); i += 2 {
		q.Set(extra[i], extra[i+1])
	}
	return journeysPath + "?" + q.Encode()
}

type option struct {
	Value, Label string
	Selected     bool
}

func stepOptions(selected string, empty string) []option {
	var out []option
	if empty != "" {
		out = append(out, option{Label: empty, Selected: selected == ""})
	}
	for _, s := range journey.Steps() {
		out = append(out, option{Value: s, Label: journey.Label(s), Selected: s == selected})
	}
	return out
}

func choices(selected string, pairs ...[2]string) []option {
	out := make([]option, len(pairs))
	for i, p := range pairs {
		out[i] = option{Value: p[0], Label: p[1], Selected: p[0] == selected}
	}
	return out
}

type journeyTab struct {
	Name, URL string
	Active    bool
}

type funnelRow struct {
	N                 int
	Step              string
	Actors, Left      int
	OfFirst, OfBefore int // percent
	FromBefore        string
	SegmentURL        string // those who left, as a new segment; "" = none
}

type funnelView struct {
	journey.FunnelResult
	Rows  []funnelRow
	Ready []journeyTab
	Picks [][]option // one select per possible step
}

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

type journeysData struct {
	CSRF, Notice, EmailError string
	Confirm                  *flagConfirm
	View                     journeyView
	Tabs                     []journeyTab
	Hidden                   []hiddenField // the view without the filters, for the filter form
	Platforms, Datas         []option
	Flow                     *flowView
	Starts, Directions       []option
	Funnel                   *funnelView
	Windows                  []option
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

func (h *Handler) journeysFailed(w http.ResponseWriter, r *http.Request, err error) {
	h.cfg.Log.ErrorContext(r.Context(), "admin: journeys failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	http.Error(w, "something failed (see the log page)", http.StatusInternalServerError)
}

func (h *Handler) renderJourneys(w http.ResponseWriter, r *http.Request, status int, d journeysData) {
	v := d.View
	var errs []string
	d.CSRF, d.DemoAllowed, d.DemoSizes = h.sessionCSRF(r), h.demoAllowed(), journey.DemoSizes()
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
	d.Platforms = choices(v.Filter.Platform, [2]string{"", "any"}, [2]string{"android", "Android"}, [2]string{"ios", "iOS"})
	d.Datas = choices(v.Filter.Data, [2]string{"", "real and demo"}, [2]string{journey.DataReal, "real only"}, [2]string{journey.DataDemo, "demo only"})
	demo, err := h.cfg.Journeys.DemoCounts(r.Context())
	if err != nil {
		h.loadErr(r, "demo data", err, &errs)
	}
	d.Demo = demo

	switch v.View {
	case viewFlow:
		d.Starts = stepOptions(v.Start, "")
		dir := "next"
		if v.Reverse {
			dir = "back"
		}
		d.Directions = choices(dir, [2]string{"next", "where they go next"}, [2]string{"back", "how they got there"})
		res, err := h.cfg.Journeys.Flow(r.Context(), v.Filter, v.Start, v.Reverse)
		if err != nil {
			h.loadErr(r, "flow", err, &errs)
		} else {
			d.Flow = &flowView{FlowResult: res, Diagram: drawFlow(res.Flow)}
		}
	case viewFunnel:
		d.Funnel = h.funnelView(r, v, &errs)
		for _, w := range funnelWindows {
			d.Windows = append(d.Windows, option{Value: w.Key, Label: w.Name, Selected: w.Key == v.Window.Key})
		}
	case viewUser:
		d.User = h.userView(r, v, &errs)
		if v.UserID != "" && d.User.Profile == nil && len(errs) == 0 {
			status, d.EmailError = http.StatusNotFound, "That account no longer exists."
		}
	}
	h.render(w, r, status, "journeys", h.withErrors(h.page(r, "journeys", d), errs))
}

func (h *Handler) funnelView(r *http.Request, v journeyView, errs *[]string) *funnelView {
	out := &funnelView{}
	for _, f := range journey.ReadyFunnels() {
		to := v
		to.Steps = f.Steps
		out.Ready = append(out.Ready, journeyTab{Name: f.Name, URL: to.url(), Active: slices.Equal(f.Steps, v.Steps)})
	}
	for i := range journey.FunnelMaxSteps {
		selected, empty := "", "(no step)"
		if i < len(v.Steps) {
			selected = v.Steps[i]
		}
		if i < journey.FunnelMinSteps {
			empty = ""
		}
		out.Picks = append(out.Picks, stepOptions(selected, empty))
	}
	if len(v.Steps) < journey.FunnelMinSteps {
		*errs = append(*errs, "funnel (choose at least 2 steps)")
		return out
	}
	res, err := h.cfg.Journeys.Funnel(r.Context(), v.Filter, v.Steps, v.Window.Length)
	if err != nil {
		h.loadErr(r, "funnel", err, errs)
		return out
	}
	out.FunnelResult = res
	percent := func(n, of int) int {
		if of == 0 {
			return 0
		}
		return (n*100 + of/2) / of
	}
	before := 0
	for i, s := range res.Steps {
		row := funnelRow{N: i + 1, Step: journey.Label(s.Step), Actors: s.Actors, FromBefore: "-"}
		row.OfFirst = percent(s.Actors, res.Steps[0].Actors)
		if i > 0 {
			row.OfBefore, row.Left = percent(s.Actors, before), before-s.Actors
			if row.Left > 0 {
				row.SegmentURL = droppedURL(v, i, h.cfg.Clock.Now())
			}
			if s.Actors > 0 {
				row.FromBefore = humanDuration(s.Median)
			}
		}
		before = s.Actors
		out.Rows = append(out.Rows, row)
	}
	return out
}

// droppedURL prefills a segment with those who did the steps before steps[i]
// and not steps[i], looking back as far as the first day of the funnel. "" when
// the same step comes earlier too: the two conditions would contradict.
func droppedURL(v journeyView, i int, now time.Time) string {
	if slices.Contains(v.Steps[:i], v.Steps[i]) {
		return ""
	}
	since, _ := v.Filter.Bounds()
	days := int((now.UnixMilli() - since + (24 * time.Hour).Milliseconds() - 1) / (24 * time.Hour).Milliseconds())
	q := url.Values{"not": {v.Steps[i]}, "days": {strconv.Itoa(max(1, min(days, segment.MaxEventDays)))}}
	for _, s := range v.Steps[:i] {
		if !slices.Contains(q["did"], s) {
			q.Add("did", s)
		}
	}
	return segmentsPath + "/new?" + q.Encode()
}

// userView loads the profile and one page of the timeline of v.UserID. A nil
// profile with no error = no such account.
func (h *Handler) userView(r *http.Request, v journeyView, errs *[]string) userView {
	var out userView
	if v.UserID == "" {
		return out
	}
	ctx := r.Context()
	u, found, err := h.cfg.Credits.User(ctx, v.UserID)
	if err != nil {
		h.loadErr(r, "account", err, errs)
	}
	if !found {
		return out
	}
	query := url.Values{"user": {u.ID}}.Encode()
	p := &profile{
		User: u, Email: maskEmail(u.Email), Created: msTime(u.CreatedAt), Plan: "none", Balance: "no credit account yet",
		CreditURL: creditPath + "?" + query, TransactionsURL: transactionsPath + "?" + query, SubscriptionsURL: subscriptionsPath + "?" + query,
	}
	if plan, err := h.cfg.Subscriptions.AccountPlan(ctx, u.ID); err != nil {
		h.loadErr(r, "plan", err, errs)
	} else {
		p.TestAccount = plan.TestAccount
		if plan.Found {
			p.Plan, p.PlanState = plan.Sub.PlanID, plan.Sub.Status
		}
	}
	if account, ok, err := h.cfg.Credits.Account(ctx, u.ID); err != nil {
		h.loadErr(r, "credit", err, errs)
	} else if ok {
		p.Balance = strconv.FormatInt(account.Balance, 10)
	}
	activity, err := h.cfg.Journeys.Activity(ctx, u.ID)
	if err != nil {
		h.loadErr(r, "devices", err, errs)
	}
	p.LastOpen = activity.LastOpen
	android, on := false, false
	for _, dev := range activity.Devices {
		row := deviceRow{UserDevice: dev, Seen: msTime(dev.LastSeenAt), ShortID: shortID(dev.InstallationID), Push: "Not available"}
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

	t, err := h.cfg.Journeys.Timeline(ctx, u.ID, v.Filter, v.Before)
	if err != nil {
		h.loadErr(r, "timeline", err, errs)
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

func (h *Handler) journeys(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	h.renderJourneys(w, r, http.StatusOK, journeysData{View: newJourneyView(q, h.cfg.Clock.Now()), Notice: journeyNotices[q.Get("done")]})
}

// journeyForm reads the view a form was sent from. false = it has answered.
func (h *Handler) journeyForm(w http.ResponseWriter, r *http.Request) (journeyView, bool) {
	if !h.csrfForm(w, r) {
		return journeyView{}, false
	}
	return newJourneyView(r.PostForm, h.cfg.Clock.Now()), true
}

// journeysFind turns an exact email into that account's timeline. The email
// stays in the request body.
func (h *Handler) journeysFind(w http.ResponseWriter, r *http.Request) {
	v, ok := h.journeyForm(w, r)
	if !ok {
		return
	}
	v.View, v.Before = viewUser, nil
	u, found, err := h.cfg.Credits.UserByEmail(r.Context(), r.PostFormValue("email"))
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
	http.Redirect(w, r, v.url(), http.StatusSeeOther)
}

// demoReview is step one of making (users > 0) or removing demo data.
func (h *Handler) demoReview(remove bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, ok := h.journeyForm(w, r)
		if !ok {
			return
		}
		users, ok := demoSize(w, r, remove)
		if !ok {
			return
		}
		nonce, err := newNonce()
		if err != nil {
			h.journeysFailed(w, r, err)
			return
		}
		have, err := h.cfg.Journeys.DemoCounts(r.Context())
		if err != nil {
			h.journeysFailed(w, r, err)
			return
		}
		now := strconv.FormatInt(have.Users, 10)
		c := &flagConfirm{
			Key: v.url(), Title: "Make " + strconv.Itoa(users) + " demo accounts", Action: journeysPath + "/demo/apply",
			Changes: []appChange{{"Demo accounts", now, strconv.Itoa(users)}},
			Note:    "Invented accounts, devices and events of the last 30 days. They can not sign in and never get a push.",
			Fields:  append(v.Fields(), hiddenField{"users", strconv.Itoa(users)}, hiddenField{"nonce", nonce}),
		}
		if remove {
			c.Title, c.Action = "Remove all demo data", journeysPath+"/demo/remove/apply"
			c.Changes = []appChange{{"Demo accounts", now, "0"}, {"Demo events", strconv.FormatInt(have.Events, 10), "0"}}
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

// demoApply is step two: the confirmed change, once.
func (h *Handler) demoApply(remove bool) http.HandlerFunc {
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
		if !creditNonce.MatchString(nonce) {
			http.Error(w, "bad form, start again from the Journeys page", http.StatusBadRequest)
			return
		}
		_, first, err := h.demoRuns.do(r.Context(), nonce, func() (any, error) {
			// A double click cancels the first request: finish the work anyway.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), demoTimeout)
			defer cancel()
			rid := httpx.RequestIDFrom(ctx)
			if remove {
				h.cfg.Log.InfoContext(ctx, "admin: removing demo data", "requestId", rid, "actor", h.cfg.Username)
				return nil, h.cfg.Journeys.RemoveDemo(ctx)
			}
			h.cfg.Log.InfoContext(ctx, "admin: making demo data", "requestId", rid, "actor", h.cfg.Username, "users", users)
			return h.cfg.Journeys.GenerateDemo(ctx, users)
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
		http.Redirect(w, r, v.url("done", done), http.StatusSeeOther)
	}
}
