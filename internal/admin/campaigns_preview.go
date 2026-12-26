package admin

// Preview a message with sample or real values, and send a test of it to a test
// account. Accounts are named by id in URLs and shown with a masked email.

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/campaign"
)

type campaignPreview struct {
	campaign.Preview
	ID       int64
	Accounts []campaignOption
	Image    string
	Link     string
	Empty    string
}

type campaignTest struct {
	ID                 int64
	Name               string
	Accounts, Channels []campaignOption
}

// testChannels are the channels a test of the campaign can use.
func testChannels(d campaign.Definition) []campaignOption {
	var out []campaignOption
	if d.InApp {
		out = append(out, campaignOption{Value: "inapp", Label: "In-app"})
	}
	if d.Push {
		out = append(out, campaignOption{Value: "push", Label: "Push"})
	}
	if d.InApp && d.Push {
		out = append(out, campaignOption{Value: "both", Label: "Both"})
	}
	return out
}

// testAccounts as options; selected is a user id.
func (h *Handler) testAccounts(r *http.Request, selected string, errs *[]string) []campaignOption {
	list, err := h.cfg.Subscriptions.TestAccounts(r.Context())
	if err != nil {
		h.loadErr(r, "test accounts", err, errs)
	}
	var out []campaignOption
	for _, a := range list {
		out = append(out, campaignOption{Value: a.UserID, Label: maskEmail(a.Email), Selected: a.UserID == selected})
	}
	return out
}

func (h *Handler) campaignPreview(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id, err := strconv.ParseInt(q.Get("id"), 10, 64)
	if err != nil {
		http.Error(w, "no such campaign", http.StatusNotFound)
		return
	}
	p, err := h.cfg.Campaigns.Preview(r.Context(), id, q.Get("account"))
	switch {
	case errors.Is(err, campaign.ErrNotFound):
		http.Error(w, "no such campaign", http.StatusNotFound)
		return
	case errors.Is(err, campaign.ErrNotTestAccount):
		h.refuseCampaign(w, r, http.StatusBadRequest, "Only a test account can be previewed.")
		return
	case err != nil:
		h.campaignsFailed(w, r, err)
		return
	}
	var errs []string
	v := &campaignPreview{Preview: p, ID: id, Accounts: h.testAccounts(r, q.Get("account"), &errs),
		Image: p.Campaign.ImageURL, Link: p.Campaign.Link}
	var empty []string
	for _, t := range p.Texts {
		for _, name := range t.Empty {
			if n := "{" + name + "}"; !slices.Contains(empty, n) {
				empty = append(empty, n)
			}
		}
	}
	v.Empty = strings.Join(empty, ", ")
	h.renderCampaigns(w, r, http.StatusOK, campaignsData{Preview: v}, errs)
}

func (h *Handler) campaignTestForm(w http.ResponseWriter, r *http.Request) {
	c, ok := h.storedCampaign(w, r, r.URL.Query().Get("id"))
	if !ok {
		return
	}
	var errs []string
	h.renderCampaigns(w, r, http.StatusOK, campaignsData{Test: &campaignTest{ID: c.ID, Name: c.Name, Accounts: h.testAccounts(r, "", &errs), Channels: testChannels(c.Definition)}}, errs)
}

// testTarget reads the campaign and the chosen test account. false = it has
// answered.
func (h *Handler) testTarget(w http.ResponseWriter, r *http.Request) (campaign.Campaign, campaignOption, bool) {
	c, ok := h.storedCampaign(w, r, r.PostFormValue("id"))
	if !ok {
		return c, campaignOption{}, false
	}
	var errs []string
	accounts := h.testAccounts(r, r.PostFormValue("account"), &errs)
	i := slices.IndexFunc(accounts, func(o campaignOption) bool { return o.Selected })
	if i < 0 {
		h.refuseCampaign(w, r, http.StatusBadRequest, "Nothing was sent: choose a test account.")
		return c, campaignOption{}, false
	}
	return c, accounts[i], true
}

// postedChannel is the channel choice of a test. false = it has answered.
func (h *Handler) postedChannel(w http.ResponseWriter, r *http.Request, c campaign.Campaign) (campaignOption, bool) {
	options := testChannels(c.Definition)
	i := slices.IndexFunc(options, func(o campaignOption) bool { return o.Value == r.PostFormValue("channel") })
	if i < 0 {
		h.refuseCampaign(w, r, http.StatusBadRequest, "Nothing was sent: choose a channel of the campaign.")
		return campaignOption{}, false
	}
	return options[i], true
}

func (h *Handler) campaignTestReview(w http.ResponseWriter, r *http.Request) {
	if !h.csrfForm(w, r) {
		return
	}
	c, account, ok := h.testTarget(w, r)
	if !ok {
		return
	}
	channel, ok := h.postedChannel(w, r, c)
	if !ok {
		return
	}
	h.confirmCampaign(w, r, &flagConfirm{
		Title: "Send a test of “" + c.Name + "”", Action: campaignsPath + "/test/apply",
		Changes: []appChange{{"To", "", account.Label}, {"Channel", "", channel.Label}},
		Note: "The message goes to that account now, whatever the status. It is not counted and ignores limits and quiet hours. " +
			"In-app needs the in-app flag on for the account; a push leaves within 30 seconds.",
		Fields: []hiddenField{{"id", strconv.FormatInt(c.ID, 10)}, {"account", account.Value}, {"channel", channel.Value}},
	})
}

func (h *Handler) campaignTestApply(w http.ResponseWriter, r *http.Request) {
	if !h.csrfForm(w, r) {
		return
	}
	c, account, ok := h.testTarget(w, r)
	if !ok {
		return
	}
	channel, ok := h.postedChannel(w, r, c)
	if !ok {
		return
	}
	h.runCampaign(w, r, "tested", func(ctx context.Context) error {
		return h.cfg.Campaigns.SendTest(ctx, c.ID, account.Value, channel.Value != "push", channel.Value != "inapp")
	}, campaignRefusal)
}
