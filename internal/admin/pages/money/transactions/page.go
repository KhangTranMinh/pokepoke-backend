// Package transactions lists every charge and refund of the simulated payment
// (docs/design.md §13) and refunds one in two steps. An account is filtered like
// on the Credit page: its exact email is sent in a POST body, links carry the
// user id. Every link keeps the filters and the position in the list.
package transactions

import (
	"context"
	"embed"
	"net/http"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

//go:embed *.html
var files embed.FS

// Transactions reads and refunds the history (implemented by *payment.Service).
type Transactions interface {
	Transactions(ctx context.Context, userID, status string, before int64, limit int) ([]db.AdminTransaction, int64, error)
	Transaction(ctx context.Context, id string) (payment.TransactionDetail, error)
	Refund(ctx context.Context, id, actor, requestID string) (payment.Refunded, error)
}

// Credits reads a balance (implemented by *credit.Service).
type Credits interface {
	Account(ctx context.Context, userID string) (db.CreditAccount, bool, error)
}

// Accounts finds accounts (implemented by *account.Service).
type Accounts interface {
	User(ctx context.Context, id string) (db.User, bool, error)
	UserByEmail(ctx context.Context, email string) (db.User, bool, error)
}

// Cards reads a virtual card (implemented by *payment.VirtualGateway).
type Cards interface {
	Card(ctx context.Context, id int64) (db.VirtualCard, bool, error)
}

// Deps is what the page needs.
type Deps struct {
	Credits      Credits
	Transactions Transactions
	Accounts     Accounts
	Cards        Cards
}

// Page is the Transactions page.
type Page struct {
	*sharedui.Screen
	credits  Credits
	svc      Transactions
	accounts Accounts
	cards    Cards
	runs     form.OnceRuns // one run per submitted refund form
}

// NewPage parses the templates of the page.
func NewPage(site *sharedui.Site, d Deps) (*Page, error) {
	screen, err := site.Screen("transactions", files, sharedui.Options{Columns: Columns()})
	if err != nil {
		return nil, err
	}
	return &Page{Screen: screen, svc: d.Transactions, credits: d.Credits, accounts: d.Accounts, cards: d.Cards}, nil
}

// Routes registers the routes of the page.
func (h *Page) Routes(handle sharedui.Handle) {
	handle("GET "+menu.PathTransactions, h.getPage)
	handle("POST "+menu.PathTransactions, h.postReview)
	handle("POST "+menu.PathTransactions+"/find", h.postFind)
	handle("POST "+menu.PathTransactions+"/apply", h.postApply)
}

type transactionsData struct {
	CSRF, Notice, Error, EmailError string
	Confirm                         *form.Confirm
	View                            txView
	BackURL                         string // the list as it was
	Detail                          *txDetail
	Account                         string // masked email of the user filter
	Filters                         []table.Filter
	Rows                            []txRow
	NewestURL, OlderURL             string // "" = none
	AllURL                          string // drops the account filter
}

var txNotices = map[string]string{
	"saved":     "Refunded. The money is back on the card.",
	"duplicate": "This transaction had already been refunded, so nothing was changed a second time.",
}

func (h *Page) renderTransactions(w http.ResponseWriter, r *http.Request, status int, d transactionsData, errs []string) {
	d.CSRF = h.SessionCSRF(r)
	d.BackURL = d.View.url()
	h.Render(w, r, status, h.WithErrors(h.View(r, "transactions", d), errs))
}

func (h *Page) transactionsFailed(w http.ResponseWriter, r *http.Request, err error) {
	h.Log.ErrorContext(r.Context(), "admin: transactions failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	http.Error(w, "something failed, nothing was changed (see the log page)", http.StatusInternalServerError)
}

// renderTxList renders the list of d.View; d may carry a message.
func (h *Page) renderTxList(w http.ResponseWriter, r *http.Request, status int, d transactionsData) {
	v := d.View
	var errs []string
	if v.UserID != "" {
		u, found, err := h.accounts.User(r.Context(), v.UserID)
		if err != nil {
			h.transactionsFailed(w, r, err)
			return
		}
		if !found {
			http.Error(w, "unknown user", http.StatusNotFound)
			return
		}
		d.Account = format.MaskEmail(u.Email)
		d.AllURL = txView{Status: v.Status}.url()
	}
	for _, f := range []struct{ name, status string }{{"All", ""}, {"Succeeded", payment.TransactionSucceeded}, {"Failed", payment.TransactionFailed}} {
		d.Filters = append(d.Filters, table.Filter{Name: f.name, URL: txView{UserID: v.UserID, Status: f.status}.url(), Active: f.status == v.Status})
	}
	rows, next, err := h.svc.Transactions(r.Context(), v.UserID, v.Status, v.Before, table.PageSize)
	if err != nil {
		h.LoadErr(r, "transactions", err, &errs)
	}
	for _, t := range rows {
		d.Rows = append(d.Rows, newTxRow(t, v))
	}
	if v.Before > 0 {
		d.NewestURL = txView{UserID: v.UserID, Status: v.Status}.url()
	}
	if next > 0 {
		d.OlderURL = txView{UserID: v.UserID, Status: v.Status, Before: next}.url()
	}
	h.renderTransactions(w, r, status, d, errs)
}

func (h *Page) getPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	v := newTxView(q.Get)
	id := q.Get("id")
	if id == "" {
		h.renderTxList(w, r, http.StatusOK, transactionsData{View: v})
		return
	}
	if t, ok := h.transactionByID(w, r, id); ok {
		h.renderTxDetail(w, r, http.StatusOK, t, transactionsData{View: v, Notice: txNotices[q.Get("done")]})
	}
}

// postFind turns an exact email into the list of that account. The
// email stays in the request body.
func (h *Page) postFind(w http.ResponseWriter, r *http.Request) {
	if !h.CSRFForm(w, r) {
		return
	}
	v := newTxView(r.PostFormValue)
	u, found, err := h.accounts.UserByEmail(r.Context(), r.PostFormValue("email"))
	if err != nil {
		h.transactionsFailed(w, r, err)
		return
	}
	if !found {
		h.renderTxList(w, r, http.StatusNotFound, transactionsData{View: txView{Status: v.Status}, EmailError: "No account has exactly this email."})
		return
	}
	http.Redirect(w, r, txView{UserID: u.ID, Status: v.Status}.url(), http.StatusSeeOther)
}
