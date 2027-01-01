package rewards

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	cardshop "github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/rewards"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// rewardDraft is the form adding one card.
type rewardDraft struct {
	CardID, Name, Set, TCGdexRarity string
	Image                           string // preview from the TCGdex host
	RewardID                        int64  // already a reward
	Form                            rewardForm
	Error                           string
}

func (h *Page) draftReward(ctx context.Context, cardID string) (*rewardDraft, error) {
	d, err := h.shop.Draft(ctx, cardID)
	if err != nil {
		return nil, err
	}
	return &rewardDraft{
		CardID: d.Card.ID, Name: d.Card.Name, Set: d.Card.Set.Name, TCGdexRarity: d.Card.Rarity,
		Image: d.Card.Image + "/low.webp", RewardID: d.RewardID,
		Form: rewardForm{Name: d.Card.Name, Rarity: d.Rarity, Price: strconv.FormatInt(d.Price, 10), Stock: "1"},
	}, nil
}

// typedDetails reads the name, rarity and price of a form; msg says what is
// wrong with them.
func typedDetails(r *http.Request) (f rewardForm, d cardshop.Details, msg string) {
	f = rewardForm{
		Name: strings.TrimSpace(r.PostFormValue("name")), Rarity: r.PostFormValue("rarity"),
		Price: strings.TrimSpace(r.PostFormValue("price")), Stock: strings.TrimSpace(r.PostFormValue("stock")),
	}
	price, err := strconv.ParseInt(f.Price, 10, 64)
	d = cardshop.Details{Name: f.Name, Rarity: f.Rarity, Price: price}
	if err != nil || !d.Valid() {
		msg = "Give a name of 1 to 80 characters, a rarity and a price from 1 to 100000."
	}
	return f, d, msg
}

type newReward struct {
	cardID  string
	details cardshop.Details
	stock   int64
	draft   rewardDraft
}

// newRewardForm reads and checks the add form. The card itself is read from
// TCGdex again when the reward is made. false = it has answered.
func (h *Page) newRewardForm(w http.ResponseWriter, r *http.Request) (newReward, bool) {
	var n newReward
	if !h.CSRFForm(w, r) {
		return n, false
	}
	n.cardID = r.PostFormValue("card")
	f, details, msg := typedDetails(r)
	stock, err := strconv.ParseInt(f.Stock, 10, 64)
	if msg == "" && (err != nil || stock < 0 || stock > cardshop.MaxStock) {
		msg = "Stock must be a whole number from 0 to 100000."
	}
	n.details, n.stock = details, stock
	n.draft = rewardDraft{CardID: n.cardID, Name: f.Name, Form: f, Error: msg}
	if msg != "" {
		h.renderRewards(w, r, http.StatusBadRequest, rewardsData{Draft: &n.draft}, nil)
		return n, false
	}
	return n, true
}

// postReview is step one of adding a reward.
func (h *Page) postReview(w http.ResponseWriter, r *http.Request) {
	n, ok := h.newRewardForm(w, r)
	if !ok {
		return
	}
	nonce, err := form.NewNonce()
	if err != nil {
		h.rewardFailed(w, r, err)
		return
	}
	price, stock := strconv.FormatInt(n.details.Price, 10), strconv.FormatInt(n.stock, 10)
	h.renderRewards(w, r, http.StatusOK, rewardsData{Confirm: &form.Confirm{
		Title: "Add " + n.details.Name + " as a reward", Action: menu.PathRewards + "/apply",
		Changes: []widget.Change{
			{Name: "Card", Old: "-", New: n.cardID}, {Name: "Name", Old: "-", New: n.details.Name}, {Name: "Rarity", Old: "-", New: n.details.Rarity},
			{Name: "Price", Old: "-", New: price}, {Name: "Stock", Old: "-", New: stock},
		},
		Note: "The image is downloaded from TCGdex now. The reward is added switched off.",
		Fields: []form.Field{
			{Name: "card", Value: n.cardID}, {Name: "name", Value: n.details.Name}, {Name: "rarity", Value: n.details.Rarity},
			{Name: "price", Value: price}, {Name: "stock", Value: stock}, {Name: "nonce", Value: nonce},
		},
	}}, nil)
}

func (h *Page) postApply(w http.ResponseWriter, r *http.Request) {
	n, ok := h.newRewardForm(w, r)
	if !ok {
		return
	}
	nonce := r.PostFormValue("nonce")
	if !form.ValidNonce(nonce) {
		http.Error(w, "bad form, start again", http.StatusBadRequest)
		return
	}
	res, first, err := h.runs.Do(r.Context(), "add:"+nonce, func() (any, error) {
		// The work goes on when the browser gives up on the request (a double
		// click cancels the first one).
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), rewardBudget)
		defer cancel()
		return h.shop.Create(ctx, n.cardID, n.details, n.stock)
	})
	switch {
	case errors.Is(err, cardshop.ErrExists):
		n.draft.Error = "This card already is a reward, so nothing was added. Change its stock instead."
	case errors.Is(err, cardshop.ErrNoImages):
		n.draft.Error = "The image cache is off (IMAGE_DIR not set), so nothing was added."
	case errors.Is(err, cardshop.ErrInvalid):
		n.draft.Error = "Nothing was added: a value is out of bounds."
	case err != nil:
		n.draft.Error = "Nothing was added. " + h.tcgdexProblem(r, err)
	}
	if err != nil {
		h.renderRewards(w, r, http.StatusBadRequest, rewardsData{Draft: &n.draft}, nil)
		return
	}
	id, _ := res.(int64)
	done := "created"
	if !first {
		done = "duplicate"
	} else {
		h.Log.InfoContext(r.Context(), "admin: reward added", "requestId", httpx.RequestIDFrom(r.Context()), "actor", h.Actor(r.Context()),
			"rewardId", id, "card", n.cardID, "price", n.details.Price, "stock", n.stock)
	}
	redirectReward(w, r, id, done)
}

func redirectReward(w http.ResponseWriter, r *http.Request, id int64, done string) {
	http.Redirect(w, r, menu.PathRewards+"?"+url.Values{"id": {strconv.FormatInt(id, 10)}, "done": {done}}.Encode(), http.StatusSeeOther)
}
