package campaigns

import (
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/campaign"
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
