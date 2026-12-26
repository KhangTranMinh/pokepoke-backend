package admin

// The report dialog of a campaign: campaign.Report turned into words and rates.
// A rate without anybody to count is "–", never 0 or NaN.

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/campaign"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/journey"
)

var reasonWords = map[string]string{
	campaign.ReasonExpired:        "expired before it could be delivered",
	campaign.ReasonUser:           "not a real account",
	campaign.ReasonSegment:        "no longer in the segment",
	campaign.ReasonGoal:           "had already done the goal",
	campaign.ReasonPreference:     "promotions switched off",
	campaign.ReasonSuperseded:     "the trigger happened again",
	campaign.ReasonAlreadyWaiting: "a message was already waiting",
	campaign.ReasonEnded:          "the campaign was ended",
	campaign.ReasonStopped:        "emergency stop",
	campaign.ReasonNoDevice:       "no device that can receive a push",
	campaign.ReasonFrequency:      "push limit reached (2 a day, 5 a week)",
	campaign.ReasonQuietHours:     "quiet hours, expired before 08:00",
	campaign.ReasonSeenInApp:      "already seen in the app",
	campaign.ReasonOpenedPush:     "already opened from the push",
}

func reasonCounts(list []campaign.Count) []reportLine {
	out := make([]reportLine, len(list))
	for i, c := range list {
		words := reasonWords[c.Reason]
		if words == "" {
			words = c.Reason
		}
		out[i] = reportLine{Label: words, People: c.People}
	}
	return out
}

// percent of n in all, one decimal.
func percent(n, all int64) string {
	if all <= 0 {
		return "–"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(n)/float64(all))
}

type reportLine struct {
	Label  string
	People int64
	Rate   string // of the step above
}

// reportCell is one number of the channel table.
type reportCell struct {
	People int64
	Rate   string
}

type reportChannelRow struct {
	Label string
	Cells []reportCell
}

type reportLost struct {
	Channel string
	Lines   []reportLine
}

type reportGroup struct {
	Name string
	campaign.Group
	Rate string
}

type campaignReport struct {
	Name, Status, When, Goal string
	Funnel                   []reportLine
	Blocked                  []reportLine
	Channels                 []string
	ChannelRows              []reportChannelRow
	Lost                     []reportLost
	Unknown, Waiting         int64 // messages with no result yet (push unknown, not delivered yet)

	Groups     []reportGroup
	Difference string // percentage points, "" = can not be compared
	Service    bool
	Small      bool
	Open, Old  int64
	Window     string
}

func reportOf(r campaign.Report) *campaignReport {
	c := r.Campaign
	v := &campaignReport{
		Name: c.Name, Status: c.Status, When: campaignWhen(c.Definition), Service: c.Category == campaign.CategoryService,
		Blocked: reasonCounts(r.BlockedBy), Open: r.Sent.Open + r.Control.Open, Old: r.Sent.Expired + r.Control.Expired,
		Window: strconv.Itoa(int(campaign.ConversionWindow.Hours())),
	}
	if c.Goal != "" {
		v.Goal = journey.Label(c.Goal)
	}
	v.Funnel = []reportLine{
		{Label: "Eligible", People: r.Eligible},
		{Label: "Chosen to send", People: r.Sent.People, Rate: percent(r.Sent.People, r.Eligible)},
		{Label: "Held back (control)", People: r.Control.People, Rate: percent(r.Control.People, r.Eligible)},
		{Label: "Blocked", People: r.Blocked, Rate: percent(r.Blocked, r.Eligible)},
		{Label: "Not decided yet", People: r.Waiting, Rate: percent(r.Waiting, r.Eligible)},
	}
	v.channels(r)
	groups := []reportGroup{{Name: "Sent group", Group: r.Sent}}
	if !v.Service {
		groups = append(groups, reportGroup{Name: "Control group", Group: r.Control})
	}
	for i := range groups {
		groups[i].Rate = percent(groups[i].Converted, groups[i].Measured)
		v.Small = v.Small || !v.Service && groups[i].Measured < campaign.MinGroup
	}
	v.Groups = groups
	if !v.Service && r.Sent.Measured > 0 && r.Control.Measured > 0 {
		v.Difference = fmt.Sprintf("%+.1f", 100*(float64(r.Sent.Converted)/float64(r.Sent.Measured)-float64(r.Control.Converted)/float64(r.Control.Measured)))
	}
	return v
}

// channels fills the delivery table: one column per channel the campaign has.
func (v *campaignReport) channels(r campaign.Report) {
	type column struct {
		name string
		ch   campaign.Channel
	}
	var cols []column
	if r.Campaign.InApp {
		cols = append(cols, column{"In-app", r.InApp})
	}
	if r.Campaign.Push {
		cols = append(cols, column{"Push", r.Push})
	}
	rows := []reportChannelRow{{Label: "Message made"}, {Label: "Shown in the app / accepted by FCM"}, {Label: "Clicked / opened"}}
	if v.Goal != "" {
		rows = append(rows, reportChannelRow{Label: "… then did the goal"})
	}
	for _, col := range cols {
		ch := col.ch
		v.Channels = append(v.Channels, col.name)
		cells := []reportCell{{ch.Made, percent(ch.Made, r.Sent.People)}, {ch.Delivered, percent(ch.Delivered, ch.Made)},
			{ch.Acted, percent(ch.Acted, ch.Delivered)}, {ch.ActedConverted, percent(ch.ActedConverted, ch.ActedMeasured)}}
		for i := range rows {
			rows[i].Cells = append(rows[i].Cells, cells[i])
		}
		v.Unknown += ch.Unknown
		v.Waiting += ch.Waiting
		if len(ch.Lost) > 0 {
			v.Lost = append(v.Lost, reportLost{Channel: col.name, Lines: reasonCounts(ch.Lost)})
		}
	}
	v.ChannelRows = rows
}

func (h *Handler) campaignReport(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if err != nil {
		http.Error(w, "no such campaign", http.StatusNotFound)
		return
	}
	report, err := h.cfg.Campaigns.Report(r.Context(), id)
	switch {
	case errors.Is(err, campaign.ErrNotFound):
		http.Error(w, "no such campaign", http.StatusNotFound)
		return
	case err != nil:
		h.campaignsFailed(w, r, err)
		return
	}
	h.renderCampaigns(w, r, http.StatusOK, campaignsData{Report: reportOf(report)}, nil)
}
