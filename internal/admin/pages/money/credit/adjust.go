package credit

// Cộng / trừ credit của một tài khoản: xem lại rồi mới ghi.

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	ledger "github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// adjustment is a checked adjustment form.
type adjustment struct {
	user   db.User
	form   creditForm
	amount int64 // signed
}

// adjustForm reads and checks the adjustment form. false = it has answered.
func (h *Page) adjustForm(w http.ResponseWriter, r *http.Request) (adjustment, bool) {
	var a adjustment
	if !h.CSRFForm(w, r) {
		return a, false
	}
	u, ok := h.creditUser(w, r, r.PostFormValue("user_id"))
	if !ok {
		return a, false
	}
	a.user = u
	a.form = creditForm{
		Operation: r.PostFormValue("operation"),
		Amount:    strings.TrimSpace(r.PostFormValue("amount")),
		Note:      strings.TrimSpace(r.PostFormValue("note")),
	}
	if a.form.Operation != creditOpAdd && a.form.Operation != creditOpSubtract {
		http.Error(w, "unknown operation", http.StatusBadRequest)
		return a, false
	}
	var amountErr, noteErr string
	n, err := strconv.ParseInt(a.form.Amount, 10, 64)
	if err != nil || n < creditMinAdjust || n > creditMaxAdjust {
		amountErr = "Amount must be a whole number from 1 to 10000."
	}
	if a.form.Note == "" {
		noteErr = "A note is required: why is the balance changed?"
	} else if utf8.RuneCountInString(a.form.Note) > creditMaxNote {
		noteErr = "The note is longer than 200 characters."
	}
	if amountErr != "" || noteErr != "" {
		h.rejectAdjustment(w, r, a, amountErr, noteErr)
		return a, false
	}
	if a.amount = n; a.form.Operation == creditOpSubtract {
		a.amount = -n
	}
	return a, true
}

// rejectAdjustment shows the account again with the form as typed.
func (h *Page) rejectAdjustment(w http.ResponseWriter, r *http.Request, a adjustment, amountErr, noteErr string) {
	d, errs := h.creditAccount(r, a.user, 0)
	d.Form, d.AmountError, d.NoteError = a.form, amountErr, noteErr
	h.renderCredit(w, r, http.StatusBadRequest, creditData{Detail: d}, errs)
}

func notEnough(balance int64) string {
	return "Not enough credit: the balance is " + strconv.FormatInt(balance, 10) + "."
}

// postReview is step one: what will happen; nothing is written.
func (h *Page) postReview(w http.ResponseWriter, r *http.Request) {
	a, ok := h.adjustForm(w, r)
	if !ok {
		return
	}
	acc, has, err := h.svc.Account(r.Context(), a.user.ID)
	if err != nil {
		h.creditFailed(w, r, err)
		return
	}
	now := strconv.FormatInt(acc.Balance, 10)
	if !has {
		acc.Balance = h.svc.Welcome()
		now = strconv.FormatInt(acc.Balance, 10) + " (welcome gift, added first)"
	}
	if acc.Balance+a.amount < 0 {
		h.rejectAdjustment(w, r, a, notEnough(acc.Balance), "")
		return
	}
	nonce := make([]byte, creditNonceLength)
	if _, err := rand.Read(nonce); err != nil {
		h.creditFailed(w, r, err)
		return
	}
	verb := "Add " + a.form.Amount + " credit to "
	if a.amount < 0 {
		verb = "Take " + a.form.Amount + " credit from "
	}
	h.renderCredit(w, r, http.StatusOK, creditData{Confirm: &form.Confirm{
		Key: a.user.ID, Title: verb + a.user.DisplayName, Action: menu.PathCredit + "/apply",
		Changes: []widget.Change{{Name: "Balance", Old: now, New: strconv.FormatInt(acc.Balance+a.amount, 10)}},
		Note:    format.MaskEmail(a.user.Email) + ". Note kept in the history: " + a.form.Note,
		Fields: []form.Field{
			{Name: "user_id", Value: a.user.ID}, {Name: "operation", Value: a.form.Operation}, {Name: "amount", Value: a.form.Amount},
			{Name: "note", Value: a.form.Note}, {Name: "nonce", Value: hex.EncodeToString(nonce)},
		},
	}}, nil)
}

// postApply is step two: the confirmed adjustment is written once.
func (h *Page) postApply(w http.ResponseWriter, r *http.Request) {
	a, ok := h.adjustForm(w, r)
	if !ok {
		return
	}
	nonce := r.PostFormValue("nonce")
	if !form.ValidNonce(nonce) {
		http.Error(w, "bad form, start again from the account page", http.StatusBadRequest)
		return
	}
	res, err := h.svc.Adjust(r.Context(), a.user.ID, a.amount, a.form.Note, nonce, h.Actor(r.Context()), httpx.RequestIDFrom(r.Context()))
	var short *ledger.InsufficientError
	switch {
	case errors.As(err, &short):
		// Spent between the two steps.
		h.rejectAdjustment(w, r, a, notEnough(short.Balance), "")
		return
	case err != nil:
		h.creditFailed(w, r, err)
		return
	}
	done := "saved"
	if res.Duplicate {
		done = "duplicate"
	}
	http.Redirect(w, r, menu.PathCredit+"?"+url.Values{"user": {a.user.ID}, "done": {done}}.Encode(), http.StatusSeeOther)
}
