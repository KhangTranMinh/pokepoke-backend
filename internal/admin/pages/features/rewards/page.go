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
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	cardshop "github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/rewards"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/rewards/tcgdex"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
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

// rewardCSP lets the browser load the card images of this server, which may be
// on another origin than the page, and, only where cards are picked, the
// previews of the TCGdex assets host.
func (h *Page) rewardCSP(w http.ResponseWriter, previews bool) {
	src := "'self'"
	if previews {
		src += " https://" + tcgdex.AssetsHost
	}
	// The placeholder has the origin of every image URL of this server.
	if u, err := url.Parse(h.shop.ImageURL(db.Reward{})); err == nil && u.Host != "" {
		src += " " + u.Scheme + "://" + u.Host
	}
	w.Header().Set("Content-Security-Policy", sharedui.ContentPolicy+"; img-src "+src)
}

func (h *Page) renderRewards(w http.ResponseWriter, r *http.Request, status int, d rewardsData, errs []string) {
	d.CSRF, d.Ready, d.Rarities = h.SessionCSRF(r), h.shop.Ready(), cardshop.Rarities
	h.rewardCSP(w, len(d.Found) > 0 || d.Draft != nil)
	h.Render(w, r, status, h.WithErrors(h.View(r, "rewards", d), errs))
}

// renderRewardList renders the search, the rewards and the orders.
func (h *Page) renderRewardList(w http.ResponseWriter, r *http.Request, status int, d rewardsData) {
	q := r.URL.Query()
	var errs []string
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64) // missing or bad = newest page
	rows, err := h.shop.Rewards(r.Context(), before, rewardRows+1)
	if err != nil {
		h.LoadErr(r, "rewards", err, &errs)
	}
	if len(rows) > rewardRows {
		rows = rows[:rewardRows]
		d.Older = menu.PathRewards + "?before=" + strconv.FormatInt(rows[len(rows)-1].ID, 10)
	}
	if before > 0 {
		d.Newer = menu.PathRewards
	}
	for _, s := range rows {
		d.Rows = append(d.Rows, h.rewardView(s))
	}
	beforeOrder, _ := strconv.ParseInt(q.Get("orders"), 10, 64)
	orders, err := h.shop.Orders(r.Context(), beforeOrder, rewardOrders+1)
	if err != nil {
		h.LoadErr(r, "orders", err, &errs)
	}
	if len(orders) > rewardOrders {
		orders = orders[:rewardOrders]
		d.OlderOrders = menu.PathRewards + "?orders=" + strconv.FormatInt(orders[len(orders)-1].ID, 10)
	}
	if beforeOrder > 0 {
		d.NewestOrders = menu.PathRewards
	}
	for _, o := range orders {
		d.Orders = append(d.Orders, rewardOrderView{RewardOrder: o, User: format.MaskEmail(o.Email), At: format.MsTime(o.CreatedAt)})
	}
	h.renderRewards(w, r, status, d, errs)
}

// tcgdexProblem says in the operator's words why TCGdex could not be used, and
// logs it.
func (h *Page) tcgdexProblem(r *http.Request, err error) string {
	switch {
	case errors.Is(err, tcgdex.ErrNotFound):
		return "TCGdex has no such card or image."
	case errors.Is(err, tcgdex.ErrNoImage):
		return "This card has no image on TCGdex."
	case errors.Is(err, tcgdex.ErrBadImage):
		return "The image TCGdex sent is not usable."
	}
	h.Log.WarnContext(r.Context(), "admin: TCGdex failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	return "TCGdex could not be reached. Try again in a moment (details on the log page)."
}

func (h *Page) rewardFailed(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, cardshop.ErrNotFound) {
		http.Error(w, "unknown reward", http.StatusNotFound)
		return
	}
	h.Log.ErrorContext(r.Context(), "admin: reward failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	http.Error(w, "something failed (see the log page)", http.StatusInternalServerError)
}

func (h *Page) rewardByID(w http.ResponseWriter, r *http.Request, raw string) (db.RewardStats, bool) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id < 1 {
		http.Error(w, "unknown reward", http.StatusNotFound)
		return db.RewardStats{}, false
	}
	s, err := h.shop.Reward(r.Context(), id)
	if err != nil {
		h.rewardFailed(w, r, err)
		return db.RewardStats{}, false
	}
	return s, true
}

// renderReward renders one reward; typed nil fills the edit form with what is
// stored.
func (h *Page) renderReward(w http.ResponseWriter, r *http.Request, status int, s db.RewardStats, typed *rewardForm, d rewardsData) {
	v := h.rewardView(s)
	d.Detail = &v
	d.Edit = rewardForm{Name: s.Name, Rarity: s.Rarity, Price: strconv.FormatInt(s.Price, 10)}
	if typed != nil {
		d.Edit = *typed
	}
	h.renderRewards(w, r, status, d, nil)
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
