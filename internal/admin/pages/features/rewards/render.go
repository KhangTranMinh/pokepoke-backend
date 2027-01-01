package rewards

// Dựng các phần của trang: danh sách, một món quà, và lỗi.

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	cardshop "github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/rewards"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/rewards/tcgdex"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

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
