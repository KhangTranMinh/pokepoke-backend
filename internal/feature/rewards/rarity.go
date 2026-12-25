package rewards

import "strings"

// Rarities of a reward (docs/api.md §18).
const (
	Common    = "common"
	Rare      = "rare"
	UltraRare = "ultra_rare"
)

// Rarities lists them, lowest first.
var Rarities = []string{Common, Rare, UltraRare}

// suggestedPrices are the prices the add form starts with (idea-rewards.md).
var suggestedPrices = map[string]int64{Common: 100, Rare: 300, UltraRare: 500}

// tcgdexRarities maps the rarity names of TCGdex (GET /v2/en/rarities), lower
// case, to ours. The operator can choose another one.
var tcgdexRarities = map[string]string{
	"none": Common, "common": Common, "uncommon": Common, "promo": Common, "one diamond": Common, "two diamond": Common,

	"rare": Rare, "rare holo": Rare, "holo rare": Rare, "double rare": Rare, "rare prime": Rare, "amazing rare": Rare,
	"radiant rare": Rare, "classic collection": Rare, "pikachu rare": Rare, "shiny rare": Rare, "one shiny": Rare,
	"three diamond": Rare, "four diamond": Rare,

	"ace spec rare": UltraRare, "black white rare": UltraRare, "crown": UltraRare, "full art trainer": UltraRare,
	"futuristic rare": UltraRare, "holo rare v": UltraRare, "holo rare vmax": UltraRare, "holo rare vstar": UltraRare,
	"hyper rare": UltraRare, "illustration rare": UltraRare, "legend": UltraRare, "mega attack rare": UltraRare,
	"mega hyper rare": UltraRare, "rare holo lv.x": UltraRare, "rgb rare": UltraRare, "secret rare": UltraRare,
	"shiny ultra rare": UltraRare, "shiny rare v": UltraRare, "shiny rare vmax": UltraRare,
	"special illustration rare": UltraRare, "ultra rare": UltraRare, "one star": UltraRare, "two star": UltraRare,
	"three star": UltraRare, "two shiny": UltraRare,
}

// RarityOf suggests the rarity of a TCGdex rarity name. A name TCGdex added
// later is rare when it says so, else common.
func RarityOf(tcgdexName string) string {
	n := strings.ToLower(strings.TrimSpace(tcgdexName))
	if r, ok := tcgdexRarities[n]; ok {
		return r
	}
	if strings.Contains(n, "rare") {
		return Rare
	}
	return Common
}
