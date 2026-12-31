// Package cards shows the virtual cards of the simulated payment gateway
// (docs/design.md §13.6) with everything needed to pay with one, the history of a
// card, and tops it up or sets its balance back. A write has two steps and
// carries a nonce, so confirming twice writes once. The card data is public
// test data.
package cards

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

//go:embed *.html
var files embed.FS

// Cards reads and changes the virtual cards (implemented by *payment.Fake).
type Cards interface {
	Cards(ctx context.Context) ([]db.VirtualCard, error)
	Card(ctx context.Context, id int64) (db.VirtualCard, bool, error)
	History(ctx context.Context, cardID, beforeID int64, limit int) ([]db.VirtualCardEntry, int64, error)
	TopUp(ctx context.Context, cardID, amount int64, nonce, actor, requestID string) (payment.Change, error)
	Reset(ctx context.Context, cardID int64, nonce, actor, requestID string) (payment.Change, error)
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

// New parses the templates of the page.
func New(site *sharedui.Site, d Deps) (*Page, error) {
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

type cardView struct {
	db.VirtualCard
	Number, Expiry, Result string
}

var cardResults = map[payment.Behaviour]string{
	payment.BehaviourSuccess:         "Succeeds while the balance lasts",
	payment.BehaviourDeclined:        "Always declined",
	payment.BehaviourExpired:         "Card expired",
	payment.BehaviourOTP:             "Asks for the one-time code",
	payment.BehaviourSlow:            "Slow: succeeds after about 10 seconds",
	payment.BehaviourRenewalDeclined: "First payment succeeds, renewals are declined",
}

func newCardView(c db.VirtualCard) cardView {
	v := cardView{VirtualCard: c, Expiry: fmt.Sprintf("%02d/%02d", c.ExpiryMonth, c.ExpiryYear%100), Result: cardResults[payment.Behaviour(c.Behaviour)]}
	var groups []string
	for n := c.Number; n != ""; {
		k := min(4, len(n))
		groups, n = append(groups, n[:k]), n[k:]
	}
	v.Number = strings.Join(groups, " ")
	return v
}

type cardLine struct {
	db.VirtualCardEntry
	At       time.Time
	What     string
	User     string // masked email
	State    widget.Pill
	Declined bool
}

func newCardLine(e db.VirtualCardEntry) cardLine {
	l := cardLine{VirtualCardEntry: e, At: format.MsTime(e.CreatedAt), State: widget.Pill{Tone: "ok", Text: "succeeded"}}
	switch e.Kind {
	case payment.KindOpening:
		l.What = "Initial balance"
	case payment.KindTopUp:
		l.What = "Top up by " + e.Actor
	case payment.KindReset:
		l.What = "Balance set back by " + e.Actor
	case payment.KindRefund:
		l.What = "Refund " + e.Product
		l.State = widget.Pill{Tone: "info", Text: "refund"}
	case payment.KindCharge:
		l.What = "Payment " + e.Product
		if e.Renewal {
			l.What = "Renewal " + e.Product
		}
	}
	if e.Email != "" {
		l.User = format.MaskEmail(e.Email)
	}
	if e.Status == string(payment.StatusDeclined) {
		l.Declined, l.State = true, widget.Pill{Tone: "bad", Text: e.FailureCode}
	}
	return l
}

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

type cardChange struct {
	card   db.VirtualCard
	op     string
	amount int64 // of a top up
}

// cardForm reads and checks a top up or reset form. false = it has answered.
func (h *Page) cardForm(w http.ResponseWriter, r *http.Request) (cardChange, bool) {
	var c cardChange
	if !h.CSRFForm(w, r) {
		return c, false
	}
	card, ok := h.cardByID(w, r, r.PostFormValue("id"))
	if !ok {
		return c, false
	}
	c.card, c.op = card, r.PostFormValue("operation")
	switch c.op {
	case cardReset:
	case cardTopUp:
		typed := strings.TrimSpace(r.PostFormValue("amount"))
		n, err := strconv.ParseInt(typed, 10, 64)
		if err != nil || n < 1 || n > payment.MaxTopUp {
			h.renderCard(w, r, http.StatusBadRequest, card, 0, cardsData{Amount: typed, Error: "Amount must be a whole number of VND from 1 to " + format.VND(payment.MaxTopUp) + "."})
			return c, false
		}
		c.amount = n
	default:
		http.Error(w, "unknown operation", http.StatusBadRequest)
		return c, false
	}
	return c, true
}

func cardTooHigh() string {
	return "Nothing was changed: a card holds at most " + format.VND(payment.MaxBalance) + "."
}

const cardNothingToReset = "Nothing to change: the balance already is the initial one."

// postReview is step one: what will happen; nothing is written.
func (h *Page) postReview(w http.ResponseWriter, r *http.Request) {
	c, ok := h.cardForm(w, r)
	if !ok {
		return
	}
	id := strconv.FormatInt(c.card.ID, 10)
	next := c.card.Balance + c.amount
	title := "Top up card ending " + c.card.Last4() + " with " + format.VND(c.amount)
	note := "The amount is added to whatever the balance is when you confirm."
	if c.op == cardReset {
		if c.card.Balance == c.card.InitialBalance {
			h.renderCard(w, r, http.StatusOK, c.card, 0, cardsData{Notice: cardNothingToReset})
			return
		}
		next = c.card.InitialBalance
		title = "Set card ending " + c.card.Last4() + " back to " + format.VND(next)
		note = "A new line is added to the history; no line is changed. The balance ends at the initial one even if it moves before you confirm."
	}
	if next > payment.MaxBalance {
		h.renderCard(w, r, http.StatusBadRequest, c.card, 0, cardsData{Error: cardTooHigh()})
		return
	}
	nonce, err := form.NewNonce()
	if err != nil {
		h.cardFailed(w, r, err)
		return
	}
	h.renderCards(w, r, http.StatusOK, cardsData{Confirm: &form.Confirm{
		Key: id, Title: title, Action: menu.PathCards + "/apply",
		Changes: []widget.Change{{Name: "Balance", Old: format.VND(c.card.Balance), New: format.VND(next)}},
		Note:    note,
		Fields: []form.Field{
			{Name: "id", Value: id}, {Name: "operation", Value: c.op}, {Name: "amount", Value: strconv.FormatInt(c.amount, 10)}, {Name: "nonce", Value: nonce},
		},
	}}, nil)
}

// postApply is step two: the confirmed change is written once.
func (h *Page) postApply(w http.ResponseWriter, r *http.Request) {
	c, ok := h.cardForm(w, r)
	if !ok {
		return
	}
	nonce := r.PostFormValue("nonce")
	if !form.ValidNonce(nonce) {
		http.Error(w, "bad form, start again from the card page", http.StatusBadRequest)
		return
	}
	res, first, err := h.runs.Do(r.Context(), nonce, func() (any, error) {
		ctx := context.WithoutCancel(r.Context()) // a double click cancels the first request
		rid := httpx.RequestIDFrom(ctx)
		if c.op == cardReset {
			return h.svc.Reset(ctx, c.card.ID, nonce, h.Username, rid)
		}
		return h.svc.TopUp(ctx, c.card.ID, c.amount, nonce, h.Username, rid)
	})
	switch {
	case errors.Is(err, payment.ErrBalanceLimit):
		h.renderCard(w, r, http.StatusBadRequest, c.card, 0, cardsData{Error: cardTooHigh()})
		return
	case errors.Is(err, payment.ErrNothingToReset): // set back between the two steps
		h.renderCard(w, r, http.StatusOK, c.card, 0, cardsData{Notice: cardNothingToReset})
		return
	case err != nil:
		h.cardFailed(w, r, err)
		return
	}
	done := "saved"
	if change, _ := res.(payment.Change); !first || change.Duplicate {
		done = "duplicate"
	}
	http.Redirect(w, r, menu.PathCards+"?"+url.Values{"id": {strconv.FormatInt(c.card.ID, 10)}, "done": {done}}.Encode(), http.StatusSeeOther)
}
