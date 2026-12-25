package admin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// The Transactions page lists every charge and refund of the simulated payment
// (docs/plan.md §13) and refunds one in two steps. An account is filtered like
// on the Credit page: its exact email is sent in a POST body, links carry the
// user id. Every link keeps the filters and the position in the list.

const transactionsPath = "/admin/transactions"

// Transactions reads and refunds the history (implemented by *payment.Service).
type Transactions interface {
	Transactions(ctx context.Context, userID, status string, before int64, limit int) ([]db.AdminTransaction, int64, error)
	Transaction(ctx context.Context, id string) (payment.TransactionDetail, error)
	Refund(ctx context.Context, id, actor, requestID string) (payment.Refunded, error)
}

// txView is the filters and position of the list.
type txView struct {
	UserID, Status string
	Before         int64
}

func newTxView(get func(string) string) txView {
	before, _ := strconv.ParseInt(get("before"), 10, 64) // missing or bad = newest
	return txView{
		UserID: get("user"), Before: max(before, 0),
		Status: oneOf(get("status"), payment.TransactionSucceeded, payment.TransactionFailed),
	}
}

// url is this view, with extra key / value pairs.
func (v txView) url(extra ...string) string {
	q := url.Values{}
	if v.UserID != "" {
		q.Set("user", v.UserID)
	}
	if v.Status != "" {
		q.Set("status", v.Status)
	}
	if v.Before > 0 {
		q.Set("before", strconv.FormatInt(v.Before, 10))
	}
	for i := 0; i+1 < len(extra); i += 2 {
		q.Set(extra[i], extra[i+1])
	}
	if len(q) == 0 {
		return transactionsPath
	}
	return transactionsPath + "?" + q.Encode()
}

// fields is this view as the hidden fields of a form.
func (v txView) fields() []hiddenField {
	before := ""
	if v.Before > 0 {
		before = strconv.FormatInt(v.Before, 10)
	}
	return []hiddenField{{"user", v.UserID}, {"status", v.Status}, {"before", before}}
}

type txRow struct {
	db.AdminTransaction
	At    time.Time
	User  string // masked email, or "deleted account"
	State pill
	URL   string // its detail
}

func newTxRow(t db.AdminTransaction, v txView) txRow {
	row := txRow{AdminTransaction: t, At: msTime(t.CreatedAt), User: "deleted account", URL: v.url("id", t.ID), State: pill{Tone: "ok", Text: "succeeded"}}
	if t.Email != "" {
		row.User = maskEmail(t.Email)
	}
	switch {
	case t.Status == payment.TransactionFailed:
		row.State = pill{Tone: "bad", Text: t.FailureCode}
	case t.Kind == payment.KindRefund:
		row.State = pill{Tone: "info", Text: "refund"}
	case t.Refunded:
		row.State = pill{Tone: "warn", Text: "refunded"}
	}
	return row
}

type txFilter struct {
	Name, URL string
	Active    bool
}

type txDetail struct {
	Row                  txRow
	PeriodStart          time.Time
	PeriodEnd            time.Time
	Refund, Charge       *txRow // the other line of the order
	CanRefund            bool
	EndsPlan             bool   // the refund ends the running plan
	Why                  string // why it can not be refunded
	UserURL, CardURL     string
	Account              string // masked email of the user filter
	CardBalance, Balance string
}

type transactionsData struct {
	CSRF, Notice, Error, EmailError string
	Confirm                         *flagConfirm
	View                            txView
	BackURL                         string // the list as it was
	Detail                          *txDetail
	Account                         string // masked email of the user filter
	Filters                         []txFilter
	Rows                            []txRow
	NewestURL, OlderURL             string // "" = none
	AllURL                          string // drops the account filter
}

var txNotices = map[string]string{
	"saved":     "Refunded. The money is back on the card.",
	"duplicate": "This transaction had already been refunded, so nothing was changed a second time.",
}

func (h *Handler) renderTransactions(w http.ResponseWriter, r *http.Request, status int, d transactionsData, errs []string) {
	d.CSRF = h.sessionCSRF(r)
	d.BackURL = d.View.url()
	h.render(w, r, status, "transactions", h.withErrors(h.page(r, "transactions", d), errs))
}

func (h *Handler) transactionsFailed(w http.ResponseWriter, r *http.Request, err error) {
	h.cfg.Log.ErrorContext(r.Context(), "admin: transactions failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	http.Error(w, "something failed, nothing was changed (see the log page)", http.StatusInternalServerError)
}

// renderTxList renders the list of d.View; d may carry a message.
func (h *Handler) renderTxList(w http.ResponseWriter, r *http.Request, status int, d transactionsData) {
	v := d.View
	var errs []string
	if v.UserID != "" {
		u, found, err := h.cfg.Credits.User(r.Context(), v.UserID)
		if err != nil {
			h.transactionsFailed(w, r, err)
			return
		}
		if !found {
			http.Error(w, "unknown user", http.StatusNotFound)
			return
		}
		d.Account = maskEmail(u.Email)
		d.AllURL = txView{Status: v.Status}.url()
	}
	for _, f := range []struct{ name, status string }{{"All", ""}, {"Succeeded", payment.TransactionSucceeded}, {"Failed", payment.TransactionFailed}} {
		d.Filters = append(d.Filters, txFilter{Name: f.name, URL: txView{UserID: v.UserID, Status: f.status}.url(), Active: f.status == v.Status})
	}
	rows, next, err := h.cfg.Transactions.Transactions(r.Context(), v.UserID, v.Status, v.Before, PageSize)
	if err != nil {
		h.loadErr(r, "transactions", err, &errs)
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

// transactionByID loads one line. false = it has answered.
func (h *Handler) transactionByID(w http.ResponseWriter, r *http.Request, id string) (payment.TransactionDetail, bool) {
	t, err := h.cfg.Transactions.Transaction(r.Context(), id)
	switch {
	case errors.Is(err, payment.ErrTransactionNotFound):
		http.Error(w, "unknown transaction", http.StatusNotFound)
		return t, false
	case err != nil:
		h.transactionsFailed(w, r, err)
		return t, false
	}
	return t, true
}

const txAccountGone = "The account was deleted, so the credit it bought can not be taken back. It is not refunded."

func txNotEnough(balance, required int64) string {
	return "Not enough credit to take back: the balance is " + strconv.FormatInt(balance, 10) + " and " +
		strconv.FormatInt(required, 10) + " is needed. Nothing was changed."
}

// txDetailOf is the detail page of t.
func (h *Handler) txDetailOf(r *http.Request, t payment.TransactionDetail, v txView, errs *[]string) *txDetail {
	d := &txDetail{Row: newTxRow(t.Line, v), PeriodStart: msTime(t.Line.PeriodStart), PeriodEnd: msTime(t.Line.PeriodEnd),
		CardURL:  cardsPath + "?id=" + strconv.FormatInt(t.Line.CardID, 10),
		EndsPlan: t.EndsPlan}
	if t.Line.UserID != "" {
		d.UserURL = creditPath + "?" + url.Values{"user": {t.Line.UserID}}.Encode()
		a, ok, err := h.cfg.Credits.Account(r.Context(), t.Line.UserID)
		if err != nil {
			h.loadErr(r, "balance", err, errs)
		} else if ok {
			d.Balance = strconv.FormatInt(a.Balance, 10)
		}
	}
	other := func(l *db.PaymentTransaction) *txRow {
		if l == nil || l.ID == t.Line.ID {
			return nil
		}
		row := newTxRow(db.AdminTransaction{PaymentTransaction: *l}, v)
		return &row
	}
	switch {
	case t.Line.Kind == payment.KindRefund:
		d.Charge = other(t.Charge)
	case t.Refunded():
		d.Refund = other(t.Refund)
	case t.Line.Status == payment.TransactionSucceeded:
		switch err := payment.RefundBlock(t.Line.PaymentTransaction); {
		case errors.Is(err, payment.ErrAccountGone):
			d.Why = txAccountGone
		case err != nil:
			d.Why = "This kind of transaction can not be refunded."
		default:
			d.CanRefund = true
		}
	default:
		d.Why = "A failed payment took no money, so there is nothing to refund."
	}
	return d
}

func (h *Handler) renderTxDetail(w http.ResponseWriter, r *http.Request, status int, t payment.TransactionDetail, d transactionsData) {
	var errs []string
	d.Detail = h.txDetailOf(r, t, d.View, &errs)
	h.renderTransactions(w, r, status, d, errs)
}

func (h *Handler) transactions(w http.ResponseWriter, r *http.Request) {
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

// transactionsFind turns an exact email into the list of that account. The
// email stays in the request body.
func (h *Handler) transactionsFind(w http.ResponseWriter, r *http.Request) {
	if !h.csrfForm(w, r) {
		return
	}
	v := newTxView(r.PostFormValue)
	u, found, err := h.cfg.Credits.UserByEmail(r.Context(), r.PostFormValue("email"))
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

// refundForm reads the CSRF token and the transaction of a refund step. false =
// it has answered.
func (h *Handler) refundForm(w http.ResponseWriter, r *http.Request) (payment.TransactionDetail, txView, bool) {
	if !h.csrfForm(w, r) {
		return payment.TransactionDetail{}, txView{}, false
	}
	t, ok := h.transactionByID(w, r, r.PostFormValue("id"))
	return t, newTxView(r.PostFormValue), ok
}

// refundReview is step one: what will happen; nothing is written.
func (h *Handler) refundReview(w http.ResponseWriter, r *http.Request) {
	t, v, ok := h.refundForm(w, r)
	if !ok {
		return
	}
	if t.Refunded() {
		h.renderTxDetail(w, r, http.StatusOK, t, transactionsData{View: v, Notice: txNotices["duplicate"]})
		return
	}
	if err := payment.RefundBlock(t.Line.PaymentTransaction); err != nil {
		// The page itself says why.
		h.renderTxDetail(w, r, http.StatusBadRequest, t, transactionsData{View: v, Error: "Nothing was changed: this transaction can not be refunded."})
		return
	}
	a, _, err := h.cfg.Credits.Account(r.Context(), t.Line.UserID)
	if err != nil {
		h.transactionsFailed(w, r, err)
		return
	}
	if a.Balance < t.Line.Credits {
		h.renderTxDetail(w, r, http.StatusBadRequest, t, transactionsData{View: v, Error: txNotEnough(a.Balance, t.Line.Credits)})
		return
	}
	card, found, err := h.cfg.Cards.Card(r.Context(), t.Line.CardID)
	if err != nil || !found {
		h.transactionsFailed(w, r, errors.Join(err, payment.ErrUnknownCard))
		return
	}
	nonce, err := newNonce()
	if err != nil {
		h.transactionsFailed(w, r, err)
		return
	}
	bought := appChange{"Credit", strconv.FormatInt(a.Balance, 10), strconv.FormatInt(a.Balance-t.Line.Credits, 10)}
	if t.Line.Kind != payment.KindTopUpPurchase {
		bought = appChange{"Plan", "not the running period", "unchanged"}
		if t.EndsPlan {
			bought = appChange{"Plan", "running", "ends now"}
		}
	}
	h.renderTransactions(w, r, http.StatusOK, transactionsData{View: v, Confirm: &flagConfirm{
		Title:  "Refund " + vnd(t.Line.AmountVND) + " (" + t.Line.ProductID + ")",
		Action: transactionsPath + "/apply",
		Key:    v.url("id", t.Line.ID), // of the Cancel button
		Changes: []appChange{
			{"Card ending " + t.Line.CardLast4, vnd(card.Balance), vnd(card.Balance + t.Line.AmountVND)},
			bought,
		},
		Note:   maskEmail(t.Line.Email) + ". The whole amount goes back and a new line is added; no line is changed. This can not be undone.",
		Fields: append(v.fields(), hiddenField{"id", t.Line.ID}, hiddenField{"nonce", nonce}),
	}}, nil)
}

// refundApply is step two: the confirmed refund, done once.
func (h *Handler) refundApply(w http.ResponseWriter, r *http.Request) {
	t, v, ok := h.refundForm(w, r)
	if !ok {
		return
	}
	nonce := r.PostFormValue("nonce")
	if !creditNonce.MatchString(nonce) {
		http.Error(w, "bad form, start again from the transaction page", http.StatusBadRequest)
		return
	}
	res, first, err := h.refundRuns.do(r.Context(), t.Line.ID+":"+nonce, func() (any, error) {
		ctx := context.WithoutCancel(r.Context()) // a double click cancels the first request
		return h.cfg.Transactions.Refund(ctx, t.Line.ID, h.cfg.Username, httpx.RequestIDFrom(ctx))
	})
	var short *credit.InsufficientError
	msg := ""
	switch {
	case errors.As(err, &short): // spent between the two steps
		msg = txNotEnough(short.Balance, short.Required)
	case errors.Is(err, payment.ErrNotRefundable), errors.Is(err, payment.ErrAccountGone):
		msg = "Nothing was changed: this transaction can not be refunded."
	case err != nil:
		h.transactionsFailed(w, r, err)
		return
	}
	if msg != "" {
		if t, ok = h.transactionByID(w, r, t.Line.ID); ok {
			h.renderTxDetail(w, r, http.StatusBadRequest, t, transactionsData{View: v, Error: msg})
		}
		return
	}
	done := "saved"
	if out, _ := res.(payment.Refunded); !first || out.Duplicate {
		done = "duplicate"
	}
	http.Redirect(w, r, v.url("id", t.Line.ID, "done", done), http.StatusSeeOther)
}
