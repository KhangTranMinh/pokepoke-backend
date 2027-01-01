package chatbot

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
)

// Columns explains every column of the tables of this page, by table id.
func Columns() map[string][]table.Column {
	return map[string][]table.Column{
		"chatbotIntents": {
			{Name: "Intent", Help: "Which kind of answer the app got: a rule below, askPokemon, notUnderstood, outOfScope or insufficient_credit."},
			{Name: "24 hours", Help: "Messages answered with it in the last 24 hours. A message sent again is not counted twice, unless it could not be paid for."},
			{Name: "7 days", Help: "Same, over the last 7 days (includes the 24-hour ones)."},
		},
		"chatbotRules": {
			{Name: "Intent", Help: "Name of the rule. Rules are tried from top to bottom; the first that fits wins."},
			{Name: "Price", Help: "free = never charged. Charged rules are still free when there is no data to answer with."},
			{Name: "Patterns", Help: "Words looked for in the question (without diacritics). none = the Pokémon or type found is enough."},
			{Name: "Examples", Help: "Questions the rule file says must be understood as this rule."},
			{Name: "Answer", Help: "Kinds of bubbles of the answer."},
		},
	}
}
