package transactions

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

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

// transactionByID loads one line. false = it has answered.
func (h *Page) transactionByID(w http.ResponseWriter, r *http.Request, id string) (payment.TransactionDetail, bool) {
	t, err := h.svc.Transaction(r.Context(), id)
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
func (h *Page) txDetailOf(r *http.Request, t payment.TransactionDetail, v txView, errs *[]string) *txDetail {
	d := &txDetail{Row: newTxRow(t.Line, v), PeriodStart: format.MsTime(t.Line.PeriodStart), PeriodEnd: format.MsTime(t.Line.PeriodEnd),
		CardURL:  menu.PathCards + "?id=" + strconv.FormatInt(t.Line.CardID, 10),
		EndsPlan: t.EndsPlan}
	if t.Line.UserID != "" {
		d.UserURL = menu.PathCredit + "?" + url.Values{"user": {t.Line.UserID}}.Encode()
		a, ok, err := h.accounts.Account(r.Context(), t.Line.UserID)
		if err != nil {
			h.LoadErr(r, "balance", err, errs)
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

func (h *Page) renderTxDetail(w http.ResponseWriter, r *http.Request, status int, t payment.TransactionDetail, d transactionsData) {
	var errs []string
	d.Detail = h.txDetailOf(r, t, d.View, &errs)
	h.renderTransactions(w, r, status, d, errs)
}
