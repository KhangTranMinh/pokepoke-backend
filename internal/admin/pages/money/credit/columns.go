package credit

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
)

// Columns explains every column of the tables of this page, by table id.
func Columns() map[string][]table.Column {
	return map[string][]table.Column{
		"creditEntries": {
			{Name: "Time", Help: "When the entry was written (UTC)."},
			{Name: "Amount", Help: "Credit added (+) or spent (-)."},
			{Name: "Balance", Help: "Balance right after this entry."},
			{Name: "Reason", Help: "welcome = the gift of a new account; admin_adjust = changed on this page; quiz_correct / quiz_retry_correct = a quiz answered right at the first / a later try; chatbot_question = a question the chatbot answered; reward_redeem = rewards redeemed; topup = credit bought; refund = bought credit taken back, its money returned (see Transactions)."},
			{Name: "Who", Help: "Admin account that made the change; empty for changes made by the app."},
			{Name: "Note", Help: "Why an admin changed the balance. Never sent to the app."},
		},
	}
}
