// Package cards shows the virtual cards of the simulated payment gateway
// (docs/design.md §13.6) with everything needed to pay with one, the history of a
// card, and tops it up or sets its balance back. A write has two steps and
// carries a nonce, so confirming twice writes once. The card data is public
// test data.
package cards

import (
	"context"
	"embed"
	"net/http"
	"strconv"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

//go:embed *.html
var files embed.FS

// Cards reads and changes the virtual cards (implemented by *payment.VirtualGateway).
type Cards interface {
	Cards(ctx context.Context) ([]db.VirtualCard, error)
	Card(ctx context.Context, id int64) (db.VirtualCard, bool, error)
	History(ctx context.Context, cardID, beforeID int64, limit int) ([]db.VirtualCardEntry, int64, error)
	TopUp(ctx context.Context, cardID, amount int64, nonce, actor, requestID string) (payment.CardAdjustment, error)
	Reset(ctx context.Context, cardID int64, nonce, actor, requestID string) (payment.CardAdjustment, error)
}

// Deps is what the page needs.
type Deps struct {
	Cards Cards
}

// Page is the Test cards page.
type Page struct {
	*sharedui.Screen
	svc  Cards
	runs form.OnceRuns // one run per submitted balance form
}

// NewPage parses the templates of the page.
func NewPage(site *sharedui.Site, d Deps) (*Page, error) {
	screen, err := site.Screen("cards", files, sharedui.Options{Columns: Columns()})
	if err != nil {
		return nil, err
	}
	return &Page{Screen: screen, svc: d.Cards}, nil
}

// Routes registers the routes of the page.
func (h *Page) Routes(handle sharedui.Handle) {
	handle("GET "+menu.PathCards, h.getPage)
	handle("POST "+menu.PathCards, h.postReview)
	handle("POST "+menu.PathCards+"/apply", h.postApply)
}

const (
	cardTopUp = "topup"
	cardReset = "reset"
)

type cardsData struct {
	CSRF, Notice, Error string
	Confirm             *form.Confirm
	Rows                []cardView
	Detail              *cardView
	Lines               []cardLine
	Older               string // ?before= of the next page, "" = none
	Paged               bool   // not on the newest page
	Amount              string // as typed
}

var cardNotices = map[string]string{
	"saved":     "Saved. The new balance is below.",
	"duplicate": "This form had already been saved, so nothing was changed a second time.",
}

func (h *Page) renderCards(w http.ResponseWriter, r *http.Request, status int, d cardsData, errs []string) {
	d.CSRF = h.SessionCSRF(r)
	h.Render(w, r, status, h.WithErrors(h.View(r, "cards", d), errs))
}

// renderCard renders one card and a page of its history.
func (h *Page) renderCard(w http.ResponseWriter, r *http.Request, status int, c db.VirtualCard, before int64, d cardsData) {
	var errs []string
	v := newCardView(c)
	d.Detail, d.Paged = &v, before > 0
	rows, next, err := h.svc.History(r.Context(), c.ID, before, table.PageSize)
	if err != nil {
		h.LoadErr(r, "card history", err, &errs)
	}
	for _, e := range rows {
		d.Lines = append(d.Lines, newCardLine(e))
	}
	if next > 0 {
		d.Older = strconv.FormatInt(next, 10)
	}
	h.renderCards(w, r, status, d, errs)
}

func (h *Page) cardFailed(w http.ResponseWriter, r *http.Request, err error) {
	h.Log.ErrorContext(r.Context(), "admin: card failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	http.Error(w, "something failed, nothing was changed (see the log page)", http.StatusInternalServerError)
}

// cardByID looks up a card. false = it has answered.
func (h *Page) cardByID(w http.ResponseWriter, r *http.Request, raw string) (db.VirtualCard, bool) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		http.Error(w, "unknown card", http.StatusNotFound)
		return db.VirtualCard{}, false
	}
	c, found, err := h.svc.Card(r.Context(), id)
	if err != nil {
		h.cardFailed(w, r, err)
		return db.VirtualCard{}, false
	}
	if !found {
		http.Error(w, "unknown card", http.StatusNotFound)
		return db.VirtualCard{}, false
	}
	return c, true
}

func (h *Page) getPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if id := q.Get("id"); id != "" {
		if c, ok := h.cardByID(w, r, id); ok {
			before, _ := strconv.ParseInt(q.Get("before"), 10, 64) // missing or bad = newest page
			h.renderCard(w, r, http.StatusOK, c, before, cardsData{Notice: cardNotices[q.Get("done")]})
		}
		return
	}
	var errs []string
	var d cardsData
	cards, err := h.svc.Cards(r.Context())
	if err != nil {
		h.LoadErr(r, "cards", err, &errs)
	}
	for _, c := range cards {
		d.Rows = append(d.Rows, newCardView(c))
	}
	h.renderCards(w, r, http.StatusOK, d, errs)
}
