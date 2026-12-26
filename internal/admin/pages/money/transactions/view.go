package transactions

import (
	"net/url"
	"strconv"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/ui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// txView is the filters and position of the list.
type txView struct {
	UserID, Status string
	Before         int64
}

func newTxView(get func(string) string) txView {
	before, _ := strconv.ParseInt(get("before"), 10, 64) // missing or bad = newest
	return txView{
		UserID: get("user"), Before: max(before, 0),
		Status: ui.OneOf(get("status"), payment.TransactionSucceeded, payment.TransactionFailed),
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
		return ui.PathTransactions
	}
	return ui.PathTransactions + "?" + q.Encode()
}

// fields is this view as the hidden fields of a form.
func (v txView) fields() []ui.Field {
	before := ""
	if v.Before > 0 {
		before = strconv.FormatInt(v.Before, 10)
	}
	return []ui.Field{{Name: "user", Value: v.UserID}, {Name: "status", Value: v.Status}, {Name: "before", Value: before}}
}

type txRow struct {
	db.AdminTransaction
	At    time.Time
	User  string // masked email, or "deleted account"
	State ui.Pill
	URL   string // its detail
}

func newTxRow(t db.AdminTransaction, v txView) txRow {
	row := txRow{AdminTransaction: t, At: ui.MsTime(t.CreatedAt), User: "deleted account", URL: v.url("id", t.ID), State: ui.Pill{Tone: "ok", Text: "succeeded"}}
	if t.Email != "" {
		row.User = ui.MaskEmail(t.Email)
	}
	switch {
	case t.Status == payment.TransactionFailed:
		row.State = ui.Pill{Tone: "bad", Text: t.FailureCode}
	case t.Kind == payment.KindRefund:
		row.State = ui.Pill{Tone: "info", Text: "refund"}
	case t.Refunded:
		row.State = ui.Pill{Tone: "warn", Text: "refunded"}
	}
	return row
}
