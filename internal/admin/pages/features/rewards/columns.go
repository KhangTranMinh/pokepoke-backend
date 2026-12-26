package rewards

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/ui"
)

// Columns explains every column of the tables of this page, by table id.
func Columns() map[string][]ui.Column {
	return map[string][]ui.Column{
		"rewards": {
			{Name: "Reward", Help: "Number of the reward; click it to edit it, change its stock or switch it."},
			{Name: "Card", Help: "The image the apps show, with the name, the set and the TCGdex card id."},
			{Name: "Rarity", Help: "common, rare or ultra_rare; the app frames the card by it."},
			{Name: "Price", Help: "Credit, before any plan discount."},
			{Name: "Stock", Help: "Cards left. A checkout takes one away."},
			{Name: "Redeemed", Help: "Users who redeemed this card."},
			{Name: "State", Help: "on = in the shop, sold out included; off = not in the shop, still in collections."},
			{Name: "Actions", Help: "Edit name, rarity, price, stock and switch it."},
		},
		"rewardOrders": {
			{Name: "Order", Help: "Number of the checkout."},
			{Name: "User", Help: "Email of the account, masked."},
			{Name: "Cards", Help: "What was redeemed, with the price paid for each."},
			{Name: "Total", Help: "Credit paid."},
			{Name: "When", Help: "Time of the checkout (UTC)."},
		},
	}
}
