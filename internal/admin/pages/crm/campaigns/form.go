package campaigns

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/ui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/ui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/ui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/ui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/campaign"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
)

const (
	sendAtLayout = "2006-01-02T15:04"
	// The two channel checkboxes; their problem is campaign.FieldChannel.
	fieldInApp = "channel_inapp"
	fieldPush  = "channel_push"
)

type campaignOption struct {
	Value, Label string
	Selected     bool
}

// campaignLang is the fields of one language.
type campaignLang struct {
	Lang, Title string
	Optional    bool
	Open        bool
}

type campaignForm struct {
	ID, Revision int64
	Started      bool              // paused: audience and timing are fixed
	V            map[string]string // the posted values, by field name
	E            map[string]string // problems, by field name
	Message      string

	Kinds, Segments, Triggers, Goals, Categories, Templates []campaignOption
	Links, Variables                                        []string
	Languages                                               []campaignLang
}

// formFields are the fields the form posts, besides csrf, id and revision.
var formFields = func() []string {
	out := []string{campaign.FieldName, campaign.FieldKind, campaign.FieldSegment, campaign.FieldSendAt, campaign.FieldTrigger,
		campaign.FieldWait, campaign.FieldGoal, campaign.FieldCategory, campaign.FieldTemplate, campaign.FieldLink,
		campaign.FieldImage, campaign.FieldExpiry, fieldInApp, fieldPush}
	for _, l := range []string{campaign.LangVI, campaign.LangEN} {
		out = append(out, l+"_title", l+"_body", l+"_button")
		for _, v := range campaign.Variables() {
			out = append(out, l+"_fallback_"+v)
		}
	}
	return out
}()

func textValues(v map[string]string, lang string, t campaign.Text) {
	v[lang+"_title"], v[lang+"_body"], v[lang+"_button"] = t.Title, t.Body, t.Button
	for _, name := range campaign.Variables() {
		v[lang+"_fallback_"+name] = t.Fallbacks[name]
	}
}

func textOf(v map[string]string, lang string) campaign.Text {
	t := campaign.Text{Title: v[lang+"_title"], Body: strings.ReplaceAll(v[lang+"_body"], "\r\n", "\n"), Button: v[lang+"_button"], Fallbacks: map[string]string{}}
	for _, name := range campaign.Variables() {
		if f := strings.TrimSpace(v[lang+"_fallback_"+name]); f != "" {
			t.Fallbacks[name] = f
		}
	}
	return t
}

// valuesOf is a stored definition as form values.
func valuesOf(d campaign.Definition) map[string]string {
	v := map[string]string{
		campaign.FieldName: d.Name, campaign.FieldKind: d.Kind, campaign.FieldSegment: strconv.FormatInt(d.SegmentID, 10),
		campaign.FieldTrigger: d.Trigger, campaign.FieldWait: strconv.FormatInt(int64(d.Wait/time.Minute), 10), campaign.FieldGoal: d.Goal,
		campaign.FieldCategory: d.Category, campaign.FieldTemplate: d.Template, campaign.FieldLink: d.Link,
		campaign.FieldImage: d.ImageURL, campaign.FieldExpiry: strconv.FormatInt(int64(d.Expiry/time.Hour), 10),
	}
	if d.InApp {
		v[fieldInApp] = "on"
	}
	if d.Push {
		v[fieldPush] = "on"
	}
	if !d.SendAt.IsZero() {
		v[campaign.FieldSendAt] = d.SendAt.In(journey.Zone).Format(sendAtLayout)
	}
	textValues(v, campaign.LangVI, d.Content.VI)
	textValues(v, campaign.LangEN, d.Content.EN)
	return v
}

// definition reads the form values; problems that only the form can have are
// returned by field.
func definition(v map[string]string) (campaign.Definition, campaign.ValidationError) {
	problems := campaign.ValidationError{}
	number := func(field string, unit time.Duration) time.Duration {
		s := strings.TrimSpace(v[field])
		if s == "" {
			return 0
		}
		n, err := strconv.ParseInt(s, 10, 32)
		if err != nil || n < 0 {
			problems[field] = "must be a whole number"
			return 0
		}
		return time.Duration(min(n, 1_000_000)) * unit
	}
	d := campaign.Definition{
		Name: v[campaign.FieldName], Kind: v[campaign.FieldKind], Trigger: v[campaign.FieldTrigger], Goal: v[campaign.FieldGoal],
		Category: v[campaign.FieldCategory], Template: v[campaign.FieldTemplate], Link: strings.TrimSpace(v[campaign.FieldLink]),
		ImageURL: v[campaign.FieldImage], InApp: v[fieldInApp] != "", Push: v[fieldPush] != "",
		Wait: number(campaign.FieldWait, time.Minute), Expiry: number(campaign.FieldExpiry, time.Hour),
		Content: campaign.Content{VI: textOf(v, campaign.LangVI), EN: textOf(v, campaign.LangEN)},
	}
	if d.Expiry == 0 && strings.TrimSpace(v[campaign.FieldExpiry]) == "" {
		d.Expiry = campaign.DefaultExpiry
	}
	id, err := strconv.ParseInt(v[campaign.FieldSegment], 10, 64)
	if err != nil {
		problems[campaign.FieldSegment] = "unknown segment"
	}
	d.SegmentID = id
	if s := v[campaign.FieldSendAt]; s != "" && d.Kind == campaign.KindOnce {
		if d.SendAt, err = time.ParseInLocation(sendAtLayout, s, journey.Zone); err != nil {
			problems[campaign.FieldSendAt] = "must be a date and time"
		}
	}
	if d.Kind == campaign.KindBehaviour {
		d.SendAt = time.Time{}
	}
	return d, problems
}

// check is every problem of the form values.
func check(v map[string]string) (campaign.Definition, map[string]string) {
	d, problems := definition(v)
	var invalid campaign.ValidationError
	if errors.As(d.Validate(), &invalid) {
		for field, m := range invalid {
			if _, ok := problems[field]; !ok {
				problems[field] = m
			}
		}
	}
	return d, problems
}

func (h *Page) renderCampaignForm(w http.ResponseWriter, r *http.Request, status int, f *campaignForm) {
	var errs []string
	_, segments := h.segmentNames(r, &errs)
	pick := func(field string, options []campaignOption) []campaignOption {
		for i := range options {
			options[i].Selected = options[i].Value == f.V[field]
		}
		return options
	}
	steps := func(empty string) []campaignOption {
		out := []campaignOption{{Value: "", Label: empty}}
		for _, s := range campaign.Steps() {
			out = append(out, campaignOption{Value: s, Label: journey.Label(s)})
		}
		return out
	}
	f.Kinds = pick(campaign.FieldKind, []campaignOption{{Value: campaign.KindBehaviour, Label: "After a behaviour"}, {Value: campaign.KindOnce, Label: "One-off"}})
	f.Segments = pick(campaign.FieldSegment, append([]campaignOption{{Value: "0", Label: "Everyone (behaviour only)"}}, segments...))
	f.Triggers = pick(campaign.FieldTrigger, steps("Choose an event"))
	f.Goals = pick(campaign.FieldGoal, steps("No goal event"))
	f.Categories = pick(campaign.FieldCategory, []campaignOption{{Value: campaign.CategoryPromotion, Label: "Promotion"}, {Value: campaign.CategoryService, Label: "Service"}})
	f.Templates = pick(campaign.FieldTemplate, []campaignOption{{Value: campaign.TemplatePopup, Label: "Popup"}, {Value: campaign.TemplateBanner, Label: "Banner"}})
	f.Links, f.Variables = campaign.Links(), campaign.Variables()
	enUsed := !textOf(f.V, campaign.LangEN).Empty()
	for field := range f.E {
		enUsed = enUsed || strings.HasPrefix(field, campaign.LangEN+"_")
	}
	f.Languages = []campaignLang{{Lang: campaign.LangVI, Title: "Vietnamese"}, {Lang: campaign.LangEN, Title: "English (optional)", Optional: true, Open: enUsed}}
	h.renderCampaigns(w, r, status, campaignsData{Form: f}, errs)
}

func (h *Page) campaignNew(w http.ResponseWriter, r *http.Request) {
	v := valuesOf(campaign.Definition{Kind: campaign.KindBehaviour, Category: campaign.CategoryPromotion, Template: campaign.TemplatePopup,
		Wait: 30 * time.Minute, Expiry: campaign.DefaultExpiry, InApp: true})
	h.renderCampaignForm(w, r, http.StatusOK, &campaignForm{V: v})
}

func (h *Page) campaignEdit(w http.ResponseWriter, r *http.Request) {
	c, ok := h.storedCampaign(w, r, r.URL.Query().Get("id"))
	if !ok {
		return
	}
	if c.Status != campaign.StatusDraft && c.Status != campaign.StatusPaused {
		h.refuseCampaign(w, r, http.StatusConflict, "Only a draft or a paused campaign can be edited. Pause it first.")
		return
	}
	f := &campaignForm{ID: c.ID, Revision: c.Revision, Started: c.Status == campaign.StatusPaused, V: valuesOf(c.Definition)}
	if c.Err != nil {
		f.Message = "The saved text can not be read by this version of the server: type it again."
	}
	h.renderCampaignForm(w, r, http.StatusOK, f)
}

// postedCampaign reads the form. false = it has answered.
func (h *Page) postedCampaign(w http.ResponseWriter, r *http.Request) (*campaignForm, bool) {
	if !h.CSRFForm(w, r) {
		return nil, false
	}
	id, revision, ok := form.PostedIDs(r)
	if !ok {
		http.Error(w, "bad form, start again from the Campaigns page", http.StatusBadRequest)
		return nil, false
	}
	f := &campaignForm{ID: id, Revision: revision, V: map[string]string{}}
	for _, name := range formFields {
		f.V[name] = r.PostForm.Get(name)
	}
	return f, true
}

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

// campaignReview is step one of saving.
func (h *Page) campaignReview(w http.ResponseWriter, r *http.Request) {
	f, ok := h.postedCampaign(w, r)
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

// campaignApply is step two of saving.
func (h *Page) campaignApply(w http.ResponseWriter, r *http.Request) {
	f, ok := h.postedCampaign(w, r)
	if !ok {
		return
	}
	d, problems := check(f.V)
	if len(problems) > 0 {
		http.Error(w, "bad form, start again from the Campaigns page", http.StatusBadRequest)
		return
	}
	h.runCampaign(w, r, "saved", func(ctx context.Context) error {
		_, err := h.svc.Save(ctx, campaign.Change{ID: f.ID, Revision: f.Revision, Definition: d, Actor: h.Username})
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
