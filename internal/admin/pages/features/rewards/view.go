package rewards

// Dữ liệu hiển thị trên trang.

import (
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

type rewardView struct {
	db.RewardStats
	Image string
	State widget.Pill
}

// rewardForm is the name, rarity, price and stock as typed.
type rewardForm struct {
	Name, Rarity, Price, Stock string
}

type rewardFound struct {
	ID, Name, Image string
	RewardID        int64
}

type rewardOrderView struct {
	db.RewardOrder
	User string // masked email
	At   time.Time
}

type rewardsData struct {
	CSRF     string
	Ready    bool
	Notice   string
	Error    string
	Rarities []string

	Confirm *form.Confirm
	Draft   *rewardDraft
	Detail  *rewardView
	Edit    rewardForm // of Detail

	Query      string
	Searched   bool
	Found      []rewardFound
	Prev, Next string

	Rows                      []rewardView
	Older, Newer              string
	Orders                    []rewardOrderView
	OlderOrders, NewestOrders string
}

var rewardNotices = map[string]string{
	"created":   "Added, switched off. Check the card, then switch it on.",
	"duplicate": "This form had already been saved, so nothing was done a second time.",
	"saved":     "Saved. It is in effect now.",
}

func rewardStatePill(enabled bool) widget.Pill {
	if enabled {
		return widget.Pill{Tone: "ok", Text: "on"}
	}
	return widget.Pill{Text: "off"}
}

func (h *Page) rewardView(s db.RewardStats) rewardView {
	return rewardView{RewardStats: s, Image: h.shop.ImageURL(s.Reward), State: rewardStatePill(s.Enabled)}
}
