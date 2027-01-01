package campaigns

// Trang tạo và sửa chiến dịch.

import (
	"net/http"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/campaign"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
)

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

func (h *Page) getNewPage(w http.ResponseWriter, r *http.Request) {
	v := valuesOf(campaign.Definition{Kind: campaign.KindBehaviour, Category: campaign.CategoryPromotion, Template: campaign.TemplatePopup,
		Wait: 30 * time.Minute, Expiry: campaign.DefaultExpiry, InApp: true})
	h.renderCampaignForm(w, r, http.StatusOK, &campaignForm{V: v})
}

func (h *Page) getEditPage(w http.ResponseWriter, r *http.Request) {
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

// readCampaign reads the form. false = it has answered.
func (h *Page) readCampaign(w http.ResponseWriter, r *http.Request) (*campaignForm, bool) {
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
