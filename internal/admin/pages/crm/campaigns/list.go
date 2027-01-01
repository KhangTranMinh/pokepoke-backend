package campaigns

import (
	"net/http"
	"strconv"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/campaign"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
)

type campaignRow struct {
	ID, Revision                 int64
	Name, Kind, When, Audience   string
	State                        widget.Pill
	Numbers                      campaign.Numbers
	CanEdit, CanStart, CanPause  bool
	CanEnd, Resume, Broken       bool
	InApp, Push                  bool
	EditURL, PreviewURL, TestURL string
	ReportURL                    string // "" for a draft: nothing to count
}

type campaignsData struct {
	CSRF, Notice, Message string // Message: why nothing was done
	FlagOff               bool
	Devices, Accounts     int64 // registered for push
	Stop                  campaign.Stop
	Rows                  []campaignRow

	Confirm *form.Confirm
	Form    *campaignForm
	Preview *campaignPreview
	Test    *campaignTest
	Report  *campaignReport
}

var campaignStates = map[string]string{campaign.StatusDraft: "neutral", campaign.StatusRunning: "ok", campaign.StatusPaused: "warn", campaign.StatusEnded: "neutral"}

func vietnam(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(clock.Vietnam).Format("2 Jan 2006 15:04")
}

// campaignWhen is when a campaign sends, in words.
func campaignWhen(d campaign.Definition) string {
	var s string
	if d.Kind == campaign.KindOnce {
		s = "once, when started"
		if !d.SendAt.IsZero() {
			s = "once, " + vietnam(d.SendAt) + " (VN)"
		}
	} else {
		s = journey.Label(d.Trigger) + ", wait " + waitWords(d.Wait)
	}
	if d.Goal != "" {
		s += ", unless " + journey.Label(d.Goal)
	}
	return s
}

func waitWords(d time.Duration) string {
	if d == 0 {
		return "0 min"
	}
	return format.HumanDuration(d)
}

// segmentNames of the saved segments by id.
func (h *Page) segmentNames(r *http.Request, errs *[]string) (map[int64]string, []campaignOption) {
	list, err := h.groups.List(r.Context())
	if err != nil {
		h.LoadErr(r, "segments", err, errs)
	}
	names := map[int64]string{}
	options := make([]campaignOption, 0, len(list))
	for _, s := range list {
		name := s.Name
		if s.Err != nil {
			name += " (can not be read)"
		}
		names[s.ID] = name
		options = append(options, campaignOption{Value: strconv.FormatInt(s.ID, 10), Label: name})
	}
	return names, options
}

func audienceWords(id int64, names map[int64]string) string {
	if id == 0 {
		return "everyone"
	}
	if n, ok := names[id]; ok {
		return n
	}
	return "deleted segment"
}

// listData is the page under every dialog.
func (h *Page) listData(r *http.Request, errs *[]string) campaignsData {
	d := campaignsData{}
	var err error
	if d.Stop, err = h.svc.Stopped(r.Context()); err != nil {
		h.LoadErr(r, "emergency stop", err, errs)
	}
	if h.flags != nil {
		settings, users := h.flags.Settings(flags.InAppMessage)
		d.FlagOff = !settings.Enabled || settings.Percent == 0 && users == 0
	}
	if d.Devices, d.Accounts, err = h.svc.Devices(r.Context()); err != nil {
		h.LoadErr(r, "push devices", err, errs)
	}
	list, err := h.svc.List(r.Context())
	if err != nil {
		h.LoadErr(r, "campaigns", err, errs)
	}
	names, _ := h.segmentNames(r, errs)
	for _, c := range list {
		id := "?id=" + strconv.FormatInt(c.ID, 10)
		row := campaignRow{
			ID: c.ID, Revision: c.Revision, Name: c.Name, Kind: c.Category, When: campaignWhen(c.Definition),
			Audience: audienceWords(c.SegmentID, names), InApp: c.InApp, Push: c.Push, State: widget.Pill{Text: c.Status, Tone: campaignStates[c.Status]}, Numbers: c.Numbers,
			Broken:  c.Err != nil,
			CanEdit: c.Status == campaign.StatusDraft || c.Status == campaign.StatusPaused,
			EditURL: menu.PathCampaigns + "/edit" + id, PreviewURL: menu.PathCampaigns + "/preview" + id, TestURL: menu.PathCampaigns + "/test" + id,
			CanStart: c.Status == campaign.StatusDraft || c.Status == campaign.StatusPaused, Resume: c.Status == campaign.StatusPaused,
			CanPause: c.Status == campaign.StatusRunning, CanEnd: c.Status != campaign.StatusEnded,
		}
		if c.Status != campaign.StatusDraft {
			row.ReportURL = menu.PathCampaigns + "/report" + id
		}
		d.Rows = append(d.Rows, row)
	}
	return d
}

func (h *Page) getPage(w http.ResponseWriter, r *http.Request) {
	var errs []string
	d := h.listData(r, &errs)
	d.Notice = campaignNotices[r.URL.Query().Get("done")]
	h.renderCampaigns(w, r, http.StatusOK, d, errs)
}
