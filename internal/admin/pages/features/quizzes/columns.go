package quizzes

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/ui"
)

// Columns explains every column of the tables of this page, by table id.
func Columns() map[string][]ui.Column {
	return map[string][]ui.Column{
		"quizzes": {
			{Name: "Quiz", Help: "Number of the quiz; click it for the larger preview. Tick the box to switch several at once."},
			{Name: "Silhouette", Help: "The image the player sees."},
			{Name: "Answer", Help: "The Pokémon of the silhouette, with its artwork."},
			{Name: "Options", Help: "The four names offered, in the order the app shows them; the right one is marked."},
			{Name: "State", Help: "on = players get it; waiting for review = never switched on or off; off = switched off."},
			{Name: "Correct", Help: "Share of the players who answered and got it right, retries included; “-” = nobody answered yet."},
			{Name: "Created", Help: "When it was made (UTC)."},
			{Name: "Actions", Help: "Open the quiz: larger preview and switch."},
		},
	}
}
