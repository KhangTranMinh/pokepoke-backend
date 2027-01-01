package accounts

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
)

// Columns explains every column of the tables of this page, by table id.
func Columns() map[string][]table.Column {
	return map[string][]table.Column{
		"favourites": {
			{Name: "Id", Help: "Pokémon number in PokeAPI."},
			{Name: "Pokémon", Help: "Name of the Pokémon."},
			{Name: "Users", Help: "How many users have it as a favourite (the top 10, most first)."},
			{Name: "Share", Help: "Bar relative to the most favourited Pokémon."},
		},
	}
}
