package admin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/rewards"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/rewards/tcgdex"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// The Rewards page manages the card shop (docs/plan.md §8b): search TCGdex, add
// a card as a reward, edit it, add or remove stock, switch it on or off, and see
// the redeemed orders. Every write has two steps; adding a reward and changing
// stock carry a nonce, so confirming twice writes once.

const (
	rewardsPath  = "/admin/rewards"
	rewardRows   = 50
	rewardOrders = 50
	// rewardBudget bounds what one request does with TCGdex, well under the
	// server's write timeout (30 s).
	rewardBudget = 20 * time.Second

	stockAdd    = "add"
	stockRemove = "remove"
)

// Rewards manages the shop (implemented by *rewards.Service).
type Rewards interface {
	Ready() bool
	Search(ctx context.Context, name string, page int) ([]rewards.Found, bool, error)
	Draft(ctx context.Context, cardID string) (rewards.Draft, error)
	Create(ctx context.Context, cardID string, d rewards.Details, stock int64) (int64, error)
	Reward(ctx context.Context, id int64) (db.RewardStats, error)
	Rewards(ctx context.Context, beforeID int64, limit int) ([]db.RewardStats, error)
	Orders(ctx context.Context, beforeID int64, limit int) ([]db.RewardOrder, error)
	Update(ctx context.Context, id int64, d rewards.Details) error
	SetEnabled(ctx context.Context, id int64, enabled bool) error
	AddStock(ctx context.Context, id, delta int64) (int64, error)
	ImageURL(r db.Reward) string
}

type rewardView struct {
	db.RewardStats
	Image string
	State pill
}

// rewardForm is the name, rarity, price and stock as typed.
type rewardForm struct {
	Name, Rarity, Price, Stock string
}

// rewardDraft is the form adding one card.
type rewardDraft struct {
	CardID, Name, Set, TCGdexRarity string
	Image                           string // preview from the TCGdex host
	RewardID                        int64  // already a reward
	Form                            rewardForm
	Error                           string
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

	Confirm *flagConfirm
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

func rewardStatePill(enabled bool) pill {
	if enabled {
		return pill{Tone: "ok", Text: "on"}
	}
	return pill{Text: "off"}
}

func (h *Handler) rewardView(s db.RewardStats) rewardView {
	return rewardView{RewardStats: s, Image: h.cfg.Rewards.ImageURL(s.Reward), State: rewardStatePill(s.Enabled)}
}

// rewardCSP lets the browser load the card images of this server, which may be
// on another origin than the page, and, only where cards are picked, the
// previews of the TCGdex assets host.
func (h *Handler) rewardCSP(w http.ResponseWriter, previews bool) {
	src := "'self'"
	if previews {
		src += " https://" + tcgdex.AssetsHost
	}
	// The placeholder has the origin of every image URL of this server.
	if u, err := url.Parse(h.cfg.Rewards.ImageURL(db.Reward{})); err == nil && u.Host != "" {
		src += " " + u.Scheme + "://" + u.Host
	}
	w.Header().Set("Content-Security-Policy", contentPolicy+"; img-src "+src)
}

func (h *Handler) renderRewards(w http.ResponseWriter, r *http.Request, status int, d rewardsData, errs []string) {
	d.CSRF, d.Ready, d.Rarities = h.sessionCSRF(r), h.cfg.Rewards.Ready(), rewards.Rarities
	h.rewardCSP(w, len(d.Found) > 0 || d.Draft != nil)
	h.render(w, r, status, "rewards", h.withErrors(h.page(r, "rewards", d), errs))
}

// renderRewardList renders the search, the rewards and the orders.
func (h *Handler) renderRewardList(w http.ResponseWriter, r *http.Request, status int, d rewardsData) {
	q := r.URL.Query()
	var errs []string
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64) // missing or bad = newest page
	rows, err := h.cfg.Rewards.Rewards(r.Context(), before, rewardRows+1)
	if err != nil {
		h.loadErr(r, "rewards", err, &errs)
	}
	if len(rows) > rewardRows {
		rows = rows[:rewardRows]
		d.Older = rewardsPath + "?before=" + strconv.FormatInt(rows[len(rows)-1].ID, 10)
	}
	if before > 0 {
		d.Newer = rewardsPath
	}
	for _, s := range rows {
		d.Rows = append(d.Rows, h.rewardView(s))
	}
	beforeOrder, _ := strconv.ParseInt(q.Get("orders"), 10, 64)
	orders, err := h.cfg.Rewards.Orders(r.Context(), beforeOrder, rewardOrders+1)
	if err != nil {
		h.loadErr(r, "orders", err, &errs)
	}
	if len(orders) > rewardOrders {
		orders = orders[:rewardOrders]
		d.OlderOrders = rewardsPath + "?orders=" + strconv.FormatInt(orders[len(orders)-1].ID, 10)
	}
	if beforeOrder > 0 {
		d.NewestOrders = rewardsPath
	}
	for _, o := range orders {
		d.Orders = append(d.Orders, rewardOrderView{RewardOrder: o, User: maskEmail(o.Email), At: msTime(o.CreatedAt)})
	}
	h.renderRewards(w, r, status, d, errs)
}

// tcgdexProblem says in the operator's words why TCGdex could not be used, and
// logs it.
func (h *Handler) tcgdexProblem(r *http.Request, err error) string {
	switch {
	case errors.Is(err, tcgdex.ErrNotFound):
		return "TCGdex has no such card or image."
	case errors.Is(err, tcgdex.ErrNoImage):
		return "This card has no image on TCGdex."
	case errors.Is(err, tcgdex.ErrBadImage):
		return "The image TCGdex sent is not usable."
	}
	h.cfg.Log.WarnContext(r.Context(), "admin: TCGdex failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	return "TCGdex could not be reached. Try again in a moment (details on the log page)."
}

func (h *Handler) rewardFailed(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, rewards.ErrNotFound) {
		http.Error(w, "unknown reward", http.StatusNotFound)
		return
	}
	h.cfg.Log.ErrorContext(r.Context(), "admin: reward failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	http.Error(w, "something failed (see the log page)", http.StatusInternalServerError)
}

func (h *Handler) rewardByID(w http.ResponseWriter, r *http.Request, raw string) (db.RewardStats, bool) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id < 1 {
		http.Error(w, "unknown reward", http.StatusNotFound)
		return db.RewardStats{}, false
	}
	s, err := h.cfg.Rewards.Reward(r.Context(), id)
	if err != nil {
		h.rewardFailed(w, r, err)
		return db.RewardStats{}, false
	}
	return s, true
}

// renderReward renders one reward; typed nil fills the edit form with what is
// stored.
func (h *Handler) renderReward(w http.ResponseWriter, r *http.Request, status int, s db.RewardStats, typed *rewardForm, d rewardsData) {
	v := h.rewardView(s)
	d.Detail = &v
	d.Edit = rewardForm{Name: s.Name, Rarity: s.Rarity, Price: strconv.FormatInt(s.Price, 10)}
	if typed != nil {
		d.Edit = *typed
	}
	h.renderRewards(w, r, status, d, nil)
}

func (h *Handler) rewards(w http.ResponseWriter, r *http.Request) {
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
		found, more, err := h.cfg.Rewards.Search(ctx, d.Query, page)
		switch {
		case errors.Is(err, rewards.ErrInvalid):
			status, d.Error = http.StatusBadRequest, "Search for a name of at most 50 characters."
		case err != nil:
			status, d.Error = http.StatusBadGateway, h.tcgdexProblem(r, err)
		default:
			d.Searched = true
			for _, f := range found {
				d.Found = append(d.Found, rewardFound{ID: f.ID, Name: f.Name, Image: f.Image + "/low.webp", RewardID: f.RewardID})
			}
			link := func(p int) string {
				return rewardsPath + "?" + url.Values{"q": {d.Query}, "page": {strconv.Itoa(p)}}.Encode()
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

func (h *Handler) draftReward(ctx context.Context, cardID string) (*rewardDraft, error) {
	d, err := h.cfg.Rewards.Draft(ctx, cardID)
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
func typedDetails(r *http.Request) (f rewardForm, d rewards.Details, msg string) {
	f = rewardForm{
		Name: strings.TrimSpace(r.PostFormValue("name")), Rarity: r.PostFormValue("rarity"),
		Price: strings.TrimSpace(r.PostFormValue("price")), Stock: strings.TrimSpace(r.PostFormValue("stock")),
	}
	price, err := strconv.ParseInt(f.Price, 10, 64)
	d = rewards.Details{Name: f.Name, Rarity: f.Rarity, Price: price}
	if err != nil || !d.Valid() {
		msg = "Give a name of 1 to 80 characters, a rarity and a price from 1 to 100000."
	}
	return f, d, msg
}

type newReward struct {
	cardID  string
	details rewards.Details
	stock   int64
	draft   rewardDraft
}

// newRewardForm reads and checks the add form. The card itself is read from
// TCGdex again when the reward is made. false = it has answered.
func (h *Handler) newRewardForm(w http.ResponseWriter, r *http.Request) (newReward, bool) {
	var n newReward
	if !h.csrfForm(w, r) {
		return n, false
	}
	n.cardID = r.PostFormValue("card")
	f, details, msg := typedDetails(r)
	stock, err := strconv.ParseInt(f.Stock, 10, 64)
	if msg == "" && (err != nil || stock < 0 || stock > rewards.MaxStock) {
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

// rewardCreateReview is step one of adding a reward.
func (h *Handler) rewardCreateReview(w http.ResponseWriter, r *http.Request) {
	n, ok := h.newRewardForm(w, r)
	if !ok {
		return
	}
	nonce, err := newNonce()
	if err != nil {
		h.rewardFailed(w, r, err)
		return
	}
	price, stock := strconv.FormatInt(n.details.Price, 10), strconv.FormatInt(n.stock, 10)
	h.renderRewards(w, r, http.StatusOK, rewardsData{Confirm: &flagConfirm{
		Title: "Add " + n.details.Name + " as a reward", Action: rewardsPath + "/apply",
		Changes: []appChange{
			{"Card", "-", n.cardID}, {"Name", "-", n.details.Name}, {"Rarity", "-", n.details.Rarity},
			{"Price", "-", price}, {"Stock", "-", stock},
		},
		Note: "The image is downloaded from TCGdex now. The reward is added switched off.",
		Fields: []hiddenField{
			{"card", n.cardID}, {"name", n.details.Name}, {"rarity", n.details.Rarity},
			{"price", price}, {"stock", stock}, {"nonce", nonce},
		},
	}}, nil)
}

func (h *Handler) rewardCreate(w http.ResponseWriter, r *http.Request) {
	n, ok := h.newRewardForm(w, r)
	if !ok {
		return
	}
	nonce := r.PostFormValue("nonce")
	if !creditNonce.MatchString(nonce) {
		http.Error(w, "bad form, start again", http.StatusBadRequest)
		return
	}
	res, first, err := h.rewardRuns.do(r.Context(), "add:"+nonce, func() (any, error) {
		// The work goes on when the browser gives up on the request (a double
		// click cancels the first one).
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), rewardBudget)
		defer cancel()
		return h.cfg.Rewards.Create(ctx, n.cardID, n.details, n.stock)
	})
	switch {
	case errors.Is(err, rewards.ErrExists):
		n.draft.Error = "This card already is a reward, so nothing was added. Change its stock instead."
	case errors.Is(err, rewards.ErrNoImages):
		n.draft.Error = "The image cache is off (IMAGE_DIR not set), so nothing was added."
	case errors.Is(err, rewards.ErrInvalid):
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
		h.cfg.Log.InfoContext(r.Context(), "admin: reward added", "requestId", httpx.RequestIDFrom(r.Context()), "actor", h.cfg.Username,
			"rewardId", id, "card", n.cardID, "price", n.details.Price, "stock", n.stock)
	}
	redirectReward(w, r, id, done)
}

func redirectReward(w http.ResponseWriter, r *http.Request, id int64, done string) {
	http.Redirect(w, r, rewardsPath+"?"+url.Values{"id": {strconv.FormatInt(id, 10)}, "done": {done}}.Encode(), http.StatusSeeOther)
}

// rewardTarget checks the CSRF token and reads the reward of a form. false = it
// has answered.
func (h *Handler) rewardTarget(w http.ResponseWriter, r *http.Request) (db.RewardStats, bool) {
	if !h.csrfForm(w, r) {
		return db.RewardStats{}, false
	}
	return h.rewardByID(w, r, r.PostFormValue("id"))
}

// rewardEdit is both steps of changing name, rarity and price. It sets values,
// so repeating it is harmless.
func (h *Handler) rewardEdit(apply bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s, ok := h.rewardTarget(w, r)
		if !ok {
			return
		}
		f, d, msg := typedDetails(r)
		if msg != "" {
			h.renderReward(w, r, http.StatusBadRequest, s, &f, rewardsData{Error: msg})
			return
		}
		var changes []appChange
		add := func(name, from, to string) {
			if from != to {
				changes = append(changes, appChange{name, from, to})
			}
		}
		price := strconv.FormatInt(d.Price, 10)
		add("Name", s.Name, d.Name)
		add("Rarity", s.Rarity, d.Rarity)
		add("Price", strconv.FormatInt(s.Price, 10), price)
		if len(changes) == 0 {
			h.renderReward(w, r, http.StatusOK, s, nil, rewardsData{Notice: "Nothing to change."})
			return
		}
		id := strconv.FormatInt(s.ID, 10)
		if !apply {
			h.renderRewards(w, r, http.StatusOK, rewardsData{Confirm: &flagConfirm{
				Title: "Change reward #" + id + " " + s.Name, Action: rewardsPath + "/edit/apply", Changes: changes,
				Note:   "The change applies at once. Who has another price on screen is asked to confirm it at checkout.",
				Fields: []hiddenField{{"id", id}, {"name", d.Name}, {"rarity", d.Rarity}, {"price", price}},
			}}, nil)
			return
		}
		if err := h.cfg.Rewards.Update(r.Context(), s.ID, d); err != nil {
			h.rewardFailed(w, r, err)
			return
		}
		h.cfg.Log.InfoContext(r.Context(), "admin: reward changed", "requestId", httpx.RequestIDFrom(r.Context()), "actor", h.cfg.Username,
			"rewardId", s.ID, "rarity", d.Rarity, "price", d.Price)
		redirectReward(w, r, s.ID, "saved")
	}
}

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
func (h *Handler) stockForm(w http.ResponseWriter, r *http.Request) (stockChange, bool) {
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
	if err != nil || n < 1 || n > rewards.MaxStockChange {
		h.renderReward(w, r, http.StatusBadRequest, s, nil, rewardsData{Error: "Amount must be a whole number from 1 to 10000."})
		return c, false
	}
	c.amount = n
	return c, true
}

func stockRefused(stock int64) string {
	return "Nothing was changed: the stock is " + strconv.FormatInt(stock, 10) + " and must stay between 0 and 100000."
}

// rewardStockReview is step one of adding or removing stock.
func (h *Handler) rewardStockReview(w http.ResponseWriter, r *http.Request) {
	c, ok := h.stockForm(w, r)
	if !ok {
		return
	}
	next := c.reward.Stock + c.delta()
	if next < 0 || next > rewards.MaxStock {
		h.renderReward(w, r, http.StatusBadRequest, c.reward, nil, rewardsData{Error: stockRefused(c.reward.Stock)})
		return
	}
	nonce, err := newNonce()
	if err != nil {
		h.rewardFailed(w, r, err)
		return
	}
	id, amount := strconv.FormatInt(c.reward.ID, 10), strconv.FormatInt(c.amount, 10)
	title := "Add " + amount + " to the stock of " + c.reward.Name
	if c.op == stockRemove {
		title = "Remove " + amount + " from the stock of " + c.reward.Name
	}
	h.renderRewards(w, r, http.StatusOK, rewardsData{Confirm: &flagConfirm{
		Title: title, Action: rewardsPath + "/stock/apply",
		Changes: []appChange{{"Stock", strconv.FormatInt(c.reward.Stock, 10), strconv.FormatInt(next, 10)}},
		Note:    "The amount is added to whatever the stock is when you confirm, so a checkout in between is not undone.",
		Fields:  []hiddenField{{"id", id}, {"operation", c.op}, {"amount", amount}, {"nonce", nonce}},
	}}, nil)
}

// rewardStock is step two: the confirmed amount is added once.
func (h *Handler) rewardStock(w http.ResponseWriter, r *http.Request) {
	c, ok := h.stockForm(w, r)
	if !ok {
		return
	}
	nonce := r.PostFormValue("nonce")
	if !creditNonce.MatchString(nonce) {
		http.Error(w, "bad form, start again", http.StatusBadRequest)
		return
	}
	res, first, err := h.rewardRuns.do(r.Context(), "stock:"+nonce, func() (any, error) {
		return h.cfg.Rewards.AddStock(context.WithoutCancel(r.Context()), c.reward.ID, c.delta())
	})
	switch {
	case errors.Is(err, rewards.ErrStock): // changed between the two steps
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
		h.cfg.Log.InfoContext(r.Context(), "admin: reward stock changed", "requestId", httpx.RequestIDFrom(r.Context()), "actor", h.cfg.Username,
			"rewardId", c.reward.ID, "delta", c.delta(), "stock", stock)
	}
	redirectReward(w, r, c.reward.ID, done)
}

// rewardSwitch is both steps of switching a reward on or off.
func (h *Handler) rewardSwitch(apply bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s, ok := h.rewardTarget(w, r)
		if !ok {
			return
		}
		to := r.PostFormValue("to")
		if to != "on" && to != "off" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if !apply {
			id := strconv.FormatInt(s.ID, 10)
			note := "The card appears in the shop at once."
			if to == "off" {
				note = "The card leaves the shop and cannot be redeemed. Users who have it keep it in their collection."
			}
			h.renderRewards(w, r, http.StatusOK, rewardsData{Confirm: &flagConfirm{
				Title: "Switch " + s.Name + " " + to, Action: rewardsPath + "/switch/apply",
				Changes: []appChange{{"State", rewardStatePill(s.Enabled).Text, to}},
				Note:    note, Fields: []hiddenField{{"id", id}, {"to", to}},
			}}, nil)
			return
		}
		if err := h.cfg.Rewards.SetEnabled(r.Context(), s.ID, to == "on"); err != nil {
			h.rewardFailed(w, r, err)
			return
		}
		h.cfg.Log.InfoContext(r.Context(), "admin: reward switched", "requestId", httpx.RequestIDFrom(r.Context()), "actor", h.cfg.Username, "rewardId", s.ID, "to", to)
		redirectReward(w, r, s.ID, "saved")
	}
}
