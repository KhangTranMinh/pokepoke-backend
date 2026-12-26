package cards

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/ui"
)

// Columns explains every column of the tables of this page, by table id.
func Columns() map[string][]ui.Column {
	return map[string][]ui.Column{
		"cards": {
			{Name: "Number", Help: "Card number. Only numbers starting with 9999 are accepted anywhere. Click it for the history."},
			{Name: "Holder", Help: "Name to type on the payment page."},
			{Name: "Expiry", Help: "Month and year to type, MM/YY."},
			{Name: "CVV", Help: "Three digits to type. Made-up test data."},
			{Name: "Code", Help: "One-time code the page asks for; empty = this card never asks."},
			{Name: "Balance", Help: "Money on the card in this environment."},
			{Name: "Result", Help: "What paying with this card does."},
			{Name: "Actions", Help: "Open the card: history, top up and reset."},
		},
		"cardEntries": {
			{Name: "Time", Help: "When the line was written (UTC)."},
			{Name: "What", Help: "Initial balance, payment, renewal, refund, or a change made on this page, with the product paid for."},
			{Name: "User", Help: "Account that paid, email masked. Empty for the operator's lines and deleted accounts."},
			{Name: "State", Help: "succeeded, or why the payment was declined."},
			{Name: "Amount", Help: "Money into (+) or out of (-) the card. A declined payment takes 0đ."},
			{Name: "Balance", Help: "Balance right after this line."},
		},
	}
}
