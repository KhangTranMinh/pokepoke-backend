package rewards

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	cardshop "github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/rewards"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

type stockChange struct {
	reward db.RewardStats
	op     string
	amount int64 // positive
}

func (c stockChange) delta() int64 {
	if c.op == stockRemove {
		return -c.amount
	}
	return c.amount
}

// stockForm reads and checks a stock change. false = it has answered.
func (h *Page) stockForm(w http.ResponseWriter, r *http.Request) (stockChange, bool) {
	var c stockChange
	s, ok := h.rewardTarget(w, r)
	if !ok {
		return c, false
	}
	c.reward, c.op = s, r.PostFormValue("operation")
	if c.op != stockAdd && c.op != stockRemove {
		http.Error(w, "unknown operation", http.StatusBadRequest)
		return c, false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(r.PostFormValue("amount")), 10, 64)
	if err != nil || n < 1 || n > cardshop.MaxStockChange {
		h.renderReward(w, r, http.StatusBadRequest, s, nil, rewardsData{Error: "Amount must be a whole number from 1 to 10000."})
		return c, false
	}
	c.amount = n
	return c, true
}

func stockRefused(stock int64) string {
	return "Nothing was changed: the stock is " + strconv.FormatInt(stock, 10) + " and must stay between 0 and 100000."
}

// postStockReview is step one of adding or removing stock.
func (h *Page) postStockReview(w http.ResponseWriter, r *http.Request) {
	c, ok := h.stockForm(w, r)
	if !ok {
		return
	}
	next := c.reward.Stock + c.delta()
	if next < 0 || next > cardshop.MaxStock {
		h.renderReward(w, r, http.StatusBadRequest, c.reward, nil, rewardsData{Error: stockRefused(c.reward.Stock)})
		return
	}
	nonce, err := form.NewNonce()
	if err != nil {
		h.rewardFailed(w, r, err)
		return
	}
	id, amount := strconv.FormatInt(c.reward.ID, 10), strconv.FormatInt(c.amount, 10)
	title := "Add " + amount + " to the stock of " + c.reward.Name
	if c.op == stockRemove {
		title = "Remove " + amount + " from the stock of " + c.reward.Name
	}
	h.renderRewards(w, r, http.StatusOK, rewardsData{Confirm: &form.Confirm{
		Title: title, Action: menu.PathRewards + "/stock/apply",
		Changes: []widget.Change{{Name: "Stock", Old: strconv.FormatInt(c.reward.Stock, 10), New: strconv.FormatInt(next, 10)}},
		Note:    "The amount is added to whatever the stock is when you confirm, so a checkout in between is not undone.",
		Fields:  []form.Field{{Name: "id", Value: id}, {Name: "operation", Value: c.op}, {Name: "amount", Value: amount}, {Name: "nonce", Value: nonce}},
	}}, nil)
}

// postStockApply is step two: the confirmed amount is added once.
func (h *Page) postStockApply(w http.ResponseWriter, r *http.Request) {
	c, ok := h.stockForm(w, r)
	if !ok {
		return
	}
	nonce := r.PostFormValue("nonce")
	if !form.ValidNonce(nonce) {
		http.Error(w, "bad form, start again", http.StatusBadRequest)
		return
	}
	res, first, err := h.runs.Do(r.Context(), "stock:"+nonce, func() (any, error) {
		return h.shop.AddStock(context.WithoutCancel(r.Context()), c.reward.ID, c.delta())
	})
	switch {
	case errors.Is(err, cardshop.ErrStock): // changed between the two steps
		if s, ok := h.rewardByID(w, r, r.PostFormValue("id")); ok {
			h.renderReward(w, r, http.StatusBadRequest, s, nil, rewardsData{Error: stockRefused(s.Stock)})
		}
		return
	case err != nil:
		h.rewardFailed(w, r, err)
		return
	}
	done := "saved"
	if !first {
		done = "duplicate"
	} else {
		stock, _ := res.(int64)
		h.Log.InfoContext(r.Context(), "admin: reward stock changed", "requestId", httpx.RequestIDFrom(r.Context()), "actor", h.Actor(r.Context()),
			"rewardId", c.reward.ID, "delta", c.delta(), "stock", stock)
	}
	redirectReward(w, r, c.reward.ID, done)
}
