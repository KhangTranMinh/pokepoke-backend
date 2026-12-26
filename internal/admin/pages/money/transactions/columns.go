package transactions

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/ui"
)

// Columns explains every column of the tables of this page, by table id.
func Columns() map[string][]ui.Column {
	return map[string][]ui.Column{
		"transactions": {
			{Name: "Time", Help: "When the line was written (UTC). Click it for the detail and the refund."},
			{Name: "Kind", Help: "topup = credit bought; subscription_purchase / subscription_renewal = a period of a plan; refund = money given back."},
			{Name: "Product", Help: "What was paid for."},
			{Name: "Account", Help: "Email masked; deleted account = the lines outlive the account."},
			{Name: "State", Help: "succeeded; refunded = given back later (see its refund line); refund; or why the payment failed."},
			{Name: "Amount", Help: "VND charged; negative for a refund. A failed payment took nothing."},
			{Name: "Credit", Help: "Credit added (+) or taken back (-) by this line."},
			{Name: "Card", Help: "Last 4 digits of the virtual card."},
			{Name: "Actions", Help: "Open the line: detail and refund."},
		},
	}
}
