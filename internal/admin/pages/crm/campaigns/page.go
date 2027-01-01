// Package campaigns keeps the CRM campaigns of docs/design.md §13.8: the list
// with its numbers and the emergency stop. Everything else is a dialog: create
// and edit (editor.go, save.go), preview and test (preview.go), the report (report.go), and
// start / pause / end / stop, each in two steps.
package campaigns

import (
	"context"
	"embed"
	"net/http"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/campaign"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/segment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

//go:embed *.html
var files embed.FS

// Campaigns keeps and runs the campaigns (implemented by *campaign.Service).
type Campaigns interface {
	List(ctx context.Context) ([]campaign.Campaign, error)
	Get(ctx context.Context, id int64) (campaign.Campaign, error)
	Save(ctx context.Context, c campaign.Change) (int64, error)
	SetStatus(ctx context.Context, id, revision int64, action, actor string) error
	Stopped(ctx context.Context) (campaign.Stop, error)
	SetStopped(ctx context.Context, on bool, actor string) error
	Preview(ctx context.Context, id int64, userID string) (campaign.Preview, error)
	SendTest(ctx context.Context, id int64, userID string, inApp, push bool) error
	Devices(ctx context.Context) (devices, accounts int64, err error)
	Report(ctx context.Context, id int64) (campaign.Report, error)
}

// Flags tells whether apps ask for in-app messages (implemented by *flags.Service).
type Flags interface {
	Settings(key string) (flags.Settings, int)
}

// Segments lists the user groups (implemented by *segment.Service).
type Segments interface {
	List(ctx context.Context) ([]segment.Segment, error)
}

// Testers lists the accounts a test can be sent to (implemented by *payment.Service).
type Testers interface {
	TestAccounts(ctx context.Context) ([]db.TestAccount, error)
}

// Deps is what the page needs.
type Deps struct {
	Campaigns Campaigns
	Flags     Flags
	Segments  Segments
	Testers   Testers
}

// Page is the Campaigns page.
type Page struct {
	*sharedui.Screen
	svc     Campaigns
	flags   Flags
	groups  Segments
	testers Testers
	runs    form.OnceRuns // one run per confirmed campaign form
}

// NewPage parses the templates of the page.
func NewPage(site *sharedui.Site, d Deps) (*Page, error) {
	screen, err := site.Screen("campaigns", files, sharedui.Options{Columns: Columns()})
	if err != nil {
		return nil, err
	}
	return &Page{Screen: screen, svc: d.Campaigns, flags: d.Flags, groups: d.Segments, testers: d.Testers}, nil
}

// Routes registers the routes of the page.
func (h *Page) Routes(handle sharedui.Handle) {
	handle("GET "+menu.PathCampaigns, h.getPage)
	handle("GET "+menu.PathCampaigns+"/new", h.getNewPage)
	handle("GET "+menu.PathCampaigns+"/edit", h.getEditPage)
	handle("GET "+menu.PathCampaigns+"/preview", h.getPreviewPage)
	handle("GET "+menu.PathCampaigns+"/test", h.getTestPage)
	handle("GET "+menu.PathCampaigns+"/report", h.getReportPage)
	handle("POST "+menu.PathCampaigns, h.postReview)
	handle("POST "+menu.PathCampaigns+"/apply", h.postApply)
	handle("POST "+menu.PathCampaigns+"/status", h.postStatusReview)
	handle("POST "+menu.PathCampaigns+"/status/apply", h.postStatusApply)
	handle("POST "+menu.PathCampaigns+"/stop", h.postStopReview)
	handle("POST "+menu.PathCampaigns+"/stop/apply", h.postStopApply)
	handle("POST "+menu.PathCampaigns+"/test", h.postTestReview)
	handle("POST "+menu.PathCampaigns+"/test/apply", h.postTestApply)
}

var campaignNotices = map[string]string{
	"saved":     "Saved.",
	"started":   "Running. The job looks at it within 30 seconds.",
	"paused":    "Paused. Waiting messages are held.",
	"ended":     "Ended. Nothing of it will be delivered.",
	"stopped":   "Emergency stop on. Waiting messages were cancelled.",
	"released":  "Emergency stop off.",
	"tested":    "Test sent. A push leaves within 30 seconds; open or resume the app for an in-app message.",
	"duplicate": "This form had already been sent, so nothing was done a second time.",
}

func (h *Page) campaignsFailed(w http.ResponseWriter, r *http.Request, err error) {
	h.Log.ErrorContext(r.Context(), "admin: campaigns failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	http.Error(w, "something failed (see the log page)", http.StatusInternalServerError)
}

func (h *Page) renderCampaigns(w http.ResponseWriter, r *http.Request, status int, d campaignsData, errs []string) {
	d.CSRF = h.SessionCSRF(r)
	h.Render(w, r, status, h.WithErrors(h.View(r, "campaigns", d), errs))
}
