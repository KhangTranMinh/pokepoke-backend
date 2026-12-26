package admin

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/campaign"
)

func reportWith(sent, control campaign.Group) *campaignReport {
	return reportOf(campaign.Report{Campaign: campaign.Campaign{Definition: campaign.Definition{
		Kind: campaign.KindBehaviour, Trigger: "cart_added", Goal: "reward_redeemed", Category: campaign.CategoryPromotion, InApp: true}},
		Sent: sent, Control: control})
}

func TestCampaignReport_RatesAndSmallGroups(t *testing.T) {
	v := reportWith(campaign.Group{People: 120, Measured: 100, Converted: 25}, campaign.Group{People: 100, Measured: 100, Converted: 10})
	if v.Small || v.Difference != "+15.0" || v.Groups[0].Rate != "25.0%" || v.Groups[1].Rate != "10.0%" {
		t.Fatalf("%+v", v)
	}
	for _, c := range [][2]int64{{99, 100}, {100, 99}} {
		if v := reportWith(campaign.Group{Measured: c[0]}, campaign.Group{Measured: c[1]}); !v.Small {
			t.Fatal("no warning for", c)
		}
	}
	v = reportWith(campaign.Group{}, campaign.Group{})
	if !v.Small || v.Difference != "" || v.Groups[0].Rate != "–" || v.Funnel[1].Rate != "–" || v.ChannelRows[3].Cells[0].Rate != "–" {
		t.Fatalf("%+v", v)
	}
	if v := reportWith(campaign.Group{Measured: 100, Converted: 1}, campaign.Group{Measured: 100, Converted: 3}); v.Difference != "-2.0" {
		t.Fatal(v.Difference)
	}
}

func TestCampaignReport_Dialog(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	for _, f := range []struct{ name, category, goal string }{{"Promo", "promotion", "reward_redeemed"}, {"Bill", "service", ""}} {
		form := campaignFields(c)
		form.Set("name", f.name)
		form.Set("category", f.category)
		form.Set("goal", f.goal)
		e.send(t, c, "/admin/campaigns/apply", e.confirm(t, c, "/admin/campaigns", "/admin/campaigns/apply", form), http.StatusSeeOther)
	}
	mustContain(t, e.get(t, c, "/admin/campaigns"), ">draft<")
	for _, id := range []string{"1", "2"} {
		status := url.Values{"csrf": {csrfToken(c.Value)}, "id": {id}, "do": {"start"}}
		e.send(t, c, "/admin/campaigns/status/apply", e.confirm(t, c, "/admin/campaigns/status", "/admin/campaigns/status/apply", status), http.StatusSeeOther)
	}
	mustContain(t, e.get(t, c, "/admin/campaigns"), `href="/admin/campaigns/report?id=1" data-dialog`)
	body := e.get(t, c, "/admin/campaigns/report?id=1")
	mustContain(t, body, "Report “Promo”", "data-dialog-content", "Eligible", "Control group", "fewer than 100", "No difference yet",
		"drawn before quiet hours", "reward_redeemed")
	mustContain(t, e.get(t, c, "/admin/campaigns/report?id=2"), "conversion can not be measured")
	for _, p := range []string{"/admin/campaigns/report?id=9", "/admin/campaigns/report?id=x"} {
		if rec := e.do(http.MethodGet, p, nil, cookie(c)); rec.Code != http.StatusNotFound {
			t.Error(p, rec.Code)
		}
	}
	if rec := e.do(http.MethodGet, "/admin/campaigns/report?id=1", nil); rec.Code != http.StatusSeeOther {
		t.Fatal(rec.Code)
	}
}
