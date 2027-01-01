// Package rewards manages the card shop (docs/design.md §8b): search TCGdex, add
// a card as a reward, edit it, add or remove stock, switch it on or off, and
// see the redeemed orders. Every write has two steps; adding a reward and
// changing stock carry a nonce, so confirming twice writes once.
package rewards

import (
	"context"
	"embed"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	cardshop "github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/rewards"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

//go:embed *.html
var files embed.FS

const (
	rewardRows   = 50
	rewardOrders = 50
	// rewardBudget bounds what one request does with TCGdex, well under the
	// server's write timeout (30 s).
	rewardBudget = 20 * time.Second

	stockAdd    = "add"
	stockRemove = "remove"
)

// Rewards manages the shop (implemented by *cardshop.Service).
type Rewards interface {
	Ready() bool
	Search(ctx context.Context, name string, page int) ([]cardshop.Found, bool, error)
	Draft(ctx context.Context, cardID string) (cardshop.Draft, error)
	Create(ctx context.Context, cardID string, d cardshop.Details, stock int64) (int64, error)
	Reward(ctx context.Context, id int64) (db.RewardStats, error)
	Rewards(ctx context.Context, beforeID int64, limit int) ([]db.RewardStats, error)
	Orders(ctx context.Context, beforeID int64, limit int) ([]db.RewardOrder, error)
	Update(ctx context.Context, id int64, d cardshop.Details) error
	SetEnabled(ctx context.Context, id int64, enabled bool) error
	AddStock(ctx context.Context, id, delta int64) (int64, error)
	ImageURL(r db.Reward) string
}

// Deps is what the page needs.
type Deps struct {
	Rewards Rewards
}

// Page is the Rewards page.
type Page struct {
	*sharedui.Screen
	shop Rewards
	runs form.OnceRuns // one run per submitted add or stock form
}

// NewPage parses the templates of the page.
func NewPage(site *sharedui.Site, d Deps) (*Page, error) {
	screen, err := site.Screen("rewards", files, sharedui.Options{Columns: Columns()})
	if err != nil {
		return nil, err
	}
	return &Page{Screen: screen, shop: d.Rewards}, nil
}

// Routes registers the routes of the page.
func (h *Page) Routes(handle sharedui.Handle) {
	handle("GET "+menu.PathRewards, h.getPage)
	handle("POST "+menu.PathRewards, h.postReview)
	handle("POST "+menu.PathRewards+"/apply", h.postApply)
	handle("POST "+menu.PathRewards+"/edit", h.postEdit(false))
	handle("POST "+menu.PathRewards+"/edit/apply", h.postEdit(true))
	handle("POST "+menu.PathRewards+"/stock", h.postStockReview)
	handle("POST "+menu.PathRewards+"/stock/apply", h.postStockApply)
	handle("POST "+menu.PathRewards+"/switch", h.postSwitch(false))
	handle("POST "+menu.PathRewards+"/switch/apply", h.postSwitch(true))
}

func (h *Page) getPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	d := rewardsData{Notice: rewardNotices[q.Get("done")]}
	ctx, cancel := context.WithTimeout(r.Context(), rewardBudget)
	defer cancel()
	switch {
	case q.Get("id") != "":
		if s, ok := h.rewardByID(w, r, q.Get("id")); ok {
			h.renderReward(w, r, http.StatusOK, s, nil, d)
		}
		return
	case q.Get("card") != "":
		draft, err := h.draftReward(ctx, q.Get("card"))
		if err != nil {
			d.Error = h.tcgdexProblem(r, err)
			h.renderRewardList(w, r, http.StatusBadGateway, d)
			return
		}
		d.Draft = draft
		h.renderRewards(w, r, http.StatusOK, d, nil)
		return
	}
	status := http.StatusOK
	if d.Query = strings.TrimSpace(q.Get("q")); d.Query != "" {
		page, err := strconv.Atoi(q.Get("page"))
		if err != nil || page < 1 || page > 1000 {
			page = 1
		}
		found, more, err := h.shop.Search(ctx, d.Query, page)
		switch {
		case errors.Is(err, cardshop.ErrInvalid):
			status, d.Error = http.StatusBadRequest, "Search for a name of at most 50 characters."
		case err != nil:
			status, d.Error = http.StatusBadGateway, h.tcgdexProblem(r, err)
		default:
			d.Searched = true
			for _, f := range found {
				d.Found = append(d.Found, rewardFound{ID: f.ID, Name: f.Name, Image: f.Image + "/low.webp", RewardID: f.RewardID})
			}
			link := func(p int) string {
				return menu.PathRewards + "?" + url.Values{"q": {d.Query}, "page": {strconv.Itoa(p)}}.Encode()
			}
			if page > 1 {
				d.Prev = link(page - 1)
			}
			if more {
				d.Next = link(page + 1)
			}
		}
	}
	h.renderRewardList(w, r, status, d)
}
