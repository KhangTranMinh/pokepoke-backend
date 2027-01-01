package campaigns

// Lưu chiến dịch: xem lại thay đổi rồi ghi.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/campaign"
)

func channelWords(d campaign.Definition) string {
	switch {
	case d.InApp && d.Push:
		return "in-app and push"
	case d.Push:
		return "push"
	}
	return "in-app"
}

// review rows of a definition: label and words.
func (h *Page) describe(r *http.Request, d campaign.Definition) []widget.Change {
	var errs []string
	names, _ := h.segmentNames(r, &errs)
	words := func(t campaign.Text) string {
		if t.Empty() {
			return ""
		}
		s := t.Title + " — " + t.Body + " [" + t.Button + "]"
		for _, v := range campaign.Variables() {
			if f := t.Fallbacks[v]; f != "" {
				s += " · {" + v + "} → " + f
			}
		}
		return s
	}
	return []widget.Change{
		{Name: "Name", Old: "", New: d.Name}, {Name: "Audience", Old: "", New: audienceWords(d.SegmentID, names)}, {Name: "When", Old: "", New: campaignWhen(d)},
		{Name: "Category", Old: "", New: d.Category}, {Name: "Template", Old: "", New: d.Template}, {Name: "Vietnamese", Old: "", New: words(d.Content.VI)}, {Name: "English", Old: "", New: words(d.Content.EN)},
		{Name: "Link", Old: "", New: d.Link}, {Name: "Image", Old: "", New: d.ImageURL}, {Name: "Expires after", Old: "", New: format.HumanDuration(d.Expiry)}, {Name: "Channel", Old: "", New: channelWords(d)},
	}
}

// postReview is step one of saving.
func (h *Page) postReview(w http.ResponseWriter, r *http.Request) {
	f, ok := h.readCampaign(w, r)
	if !ok {
		return
	}
	d, problems := check(f.V)
	var old *campaign.Campaign
	if f.ID != 0 {
		c, ok := h.storedCampaign(w, r, strconv.FormatInt(f.ID, 10))
		if !ok {
			return
		}
		old, f.Started = &c, c.Status == campaign.StatusPaused
	}
	if len(problems) > 0 {
		f.E, f.Message = problems, "Nothing was saved: see the messages at the fields."
		h.renderCampaignForm(w, r, http.StatusBadRequest, f)
		return
	}
	title := "Create draft “" + d.Name + "”"
	changes := h.describe(r, d)
	if old != nil {
		title = "Save changes to “" + old.Name + "”"
		before := h.describe(r, old.Definition)
		var changed []widget.Change
		for i, c := range changes {
			if before[i].New != c.New {
				changed = append(changed, widget.Change{Name: c.Name, Old: before[i].New, New: c.New})
			}
		}
		changes = changed
	}
	kept := changes[:0]
	for _, c := range changes {
		if c.Old != c.New {
			kept = append(kept, c)
		}
	}
	if len(kept) == 0 {
		f.Message = "Nothing to change: this is what is saved."
		h.renderCampaignForm(w, r, http.StatusOK, f)
		return
	}
	note := "A new campaign is a draft: nothing is sent until you start it."
	if f.Started {
		note = "The campaign stays paused. Messages not yet shown get the new content when you resume."
	}
	fields := []form.Field{{Name: "id", Value: strconv.FormatInt(f.ID, 10)}, {Name: "revision", Value: strconv.FormatInt(f.Revision, 10)}}
	values := url.Values{}
	for _, name := range formFields {
		if v := f.V[name]; v != "" || name == campaign.FieldSegment {
			values.Set(name, v)
			fields = append(fields, form.Field{Name: name, Value: v})
		}
	}
	h.confirmCampaign(w, r, &form.Confirm{Title: title, Action: menu.PathCampaigns + "/apply", Changes: kept, Note: note, Fields: fields})
}

// postApply is step two of saving.
func (h *Page) postApply(w http.ResponseWriter, r *http.Request) {
	f, ok := h.readCampaign(w, r)
	if !ok {
		return
	}
	d, problems := check(f.V)
	if len(problems) > 0 {
		http.Error(w, "bad form, start again from the Campaigns page", http.StatusBadRequest)
		return
	}
	h.runCampaign(w, r, "saved", func(ctx context.Context) error {
		_, err := h.svc.Save(ctx, campaign.Change{ID: f.ID, Revision: f.Revision, Definition: d, Actor: h.Actor(ctx)})
		return err
	}, func(err error) (int, string) {
		switch {
		case errors.Is(err, campaign.ErrNameTaken):
			return http.StatusConflict, "Nothing was saved: another campaign already has this name."
		case errors.Is(err, campaign.ErrTooMany):
			return http.StatusConflict, "Nothing was saved: there are already " + strconv.Itoa(campaign.MaxCampaigns) + " campaigns."
		}
		return campaignRefusal(err)
	})
}
