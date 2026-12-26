package subscriptions

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/ui"
)

// Columns explains every column of the tables of this page, by table id.
func Columns() map[string][]ui.Column {
	return map[string][]ui.Column{
		"subscriptions": {
			{Name: "Account", Help: "Email masked. Click it for the plan, its periods and the test switch."},
			{Name: "Plan", Help: "Plan of the running period; an arrow = what it changes to at the next renewal."},
			{Name: "State", Help: "active renews itself; canceled runs until its end; past_due = a renewal was declined; expired = no benefits."},
			{Name: "Ends", Help: "End of the running period; for past_due, when the card is asked once more (UTC)."},
			{Name: "Card", Help: "Last 4 digits of the virtual card the renewals are taken from."},
			{Name: "Periods", Help: "test = the running period is a short one; test account = marked now."},
			{Name: "Started", Help: "When this run of the plan began (UTC)."},
			{Name: "Actions", Help: "Open the account: plan, periods and the test switch."},
		},
		"testAccounts": {
			{Name: "Account", Help: "Email masked."},
			{Name: "Marked", Help: "When it was marked (UTC)."},
			{Name: "By", Help: "Admin account that marked it."},
		},
		"subscriptionPeriods": {
			{Name: "Plan", Help: "Plan paid for."},
			{Name: "Start", Help: "Start of the period (UTC)."},
			{Name: "End", Help: "End of the period (UTC)."},
			{Name: "Kind", Help: "test = a short period of a test account."},
			{Name: "Order", Help: "Order of the gateway; the same one is on the transaction and the card history."},
		},
	}
}
