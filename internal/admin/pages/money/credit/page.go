// Package credit shows one account's balance and history and adds or takes away
// credit (docs/design.md §13). The account is found by its exact email sent in a
// POST body, later steps carry the user id, and a write has two steps. The
// confirmation carries a nonce, so confirming twice (double click, back button)
// writes once.
package credit

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/form"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/table"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	ledger "github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

//go:embed *.html
var files embed.FS

// Credits reads and adjusts the ledger (implemented by *ledger.Service).
type Credits interface {
	Welcome() int64
	Account(ctx context.Context, userID string) (db.CreditAccount, bool, error)
	History(ctx context.Context, userID string, beforeID int64, limit int) ([]db.CreditEntry, int64, error)
	Adjust(ctx context.Context, userID string, amount int64, note, nonce, actor, requestID string) (ledger.Result, error)
	User(ctx context.Context, id string) (db.User, bool, error)
	UserByEmail(ctx context.Context, email string) (db.User, bool, error)
}

// Deps is what the page needs.
type Deps struct {
	Credits Credits
}

// Page is the Credit page.
type Page struct {
	*sharedui.Screen
	svc Credits
}

// New parses the templates of the page.
func New(site *sharedui.Site, d Deps) (*Page, error) {
	screen, err := site.Screen("credit", files, sharedui.Options{Columns: Columns()})
	if err != nil {
		return nil, err
	}
	return &Page{Screen: screen, svc: d.Credits}, nil
}

// Routes registers the routes of the page.
func (h *Page) Routes(handle sharedui.Handle) {
	handle("GET "+menu.PathCredit, h.getPage)
	handle("POST "+menu.PathCredit, h.postReview)
	handle("POST "+menu.PathCredit+"/find", h.postFind)
	handle("POST "+menu.PathCredit+"/apply", h.postApply)
}

const (
	creditMinAdjust   = 1
	creditMaxAdjust   = 10_000
	creditMaxNote     = 200
	creditOpAdd       = "add"
	creditOpSubtract  = "subtract"
	creditNonceLength = 16 // bytes
)

type creditRow struct {
	db.CreditEntry
	At time.Time
}

// creditForm is the adjustment as typed.
type creditForm struct {
	Operation, Amount, Note string
}

// creditDetail is one account.
type creditDetail struct {
	UserID, Name, Email string // Email is masked
	HasAccount          bool
	Balance             int64
	Welcome             int64
	Form                creditForm
	AmountError         string
	NoteError           string
	Rows                []creditRow
	Older               string // ?before= of the next page, "" = none
}

type creditData struct {
	CSRF       string
	Notice     string
	EmailError string
	Detail     *creditDetail
	Confirm    *form.Confirm // step one of an adjustment
}

var creditNotices = map[string]string{
	"saved":     "Saved. The new balance is below.",
	"duplicate": "This form had already been saved, so nothing was changed a second time.",
}

func (h *Page) renderCredit(w http.ResponseWriter, r *http.Request, status int, d creditData, errs []string) {
	d.CSRF = h.SessionCSRF(r)
	h.Render(w, r, status, h.WithErrors(h.View(r, "credit", d), errs))
}

// creditAccount loads the account page of u.
func (h *Page) creditAccount(r *http.Request, u db.User, before int64) (*creditDetail, []string) {
	var errs []string
	d := &creditDetail{
		UserID: u.ID, Name: u.DisplayName, Email: format.MaskEmail(u.Email), Welcome: h.svc.Welcome(),
		Form: creditForm{Operation: creditOpAdd},
	}
	a, ok, err := h.svc.Account(r.Context(), u.ID)
	if err != nil {
		h.LoadErr(r, "balance", err, &errs)
	}
	d.HasAccount, d.Balance = ok, a.Balance
	rows, next, err := h.svc.History(r.Context(), u.ID, before, table.PageSize)
	if err != nil {
		h.LoadErr(r, "credit history", err, &errs)
	}
	for _, e := range rows {
		d.Rows = append(d.Rows, creditRow{CreditEntry: e, At: format.MsTime(e.CreatedAt)})
	}
	if next > 0 {
		d.Older = strconv.FormatInt(next, 10)
	}
	return d, errs
}

// creditUser looks up the account of a user id. false = it has answered.
func (h *Page) creditUser(w http.ResponseWriter, r *http.Request, id string) (db.User, bool) {
	u, found, err := h.svc.User(r.Context(), id)
	if err != nil {
		h.creditFailed(w, r, err)
		return db.User{}, false
	}
	if !found {
		http.Error(w, "unknown user", http.StatusNotFound)
		return db.User{}, false
	}
	return u, true
}

func (h *Page) creditFailed(w http.ResponseWriter, r *http.Request, err error) {
	h.Log.ErrorContext(r.Context(), "admin: credit failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	http.Error(w, "something failed, nothing was changed (see the log page)", http.StatusInternalServerError)
}

func (h *Page) getPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id := q.Get("user")
	if id == "" {
		h.renderCredit(w, r, http.StatusOK, creditData{}, nil)
		return
	}
	u, ok := h.creditUser(w, r, id)
	if !ok {
		return
	}
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64) // missing or bad = newest page
	d, errs := h.creditAccount(r, u, before)
	h.renderCredit(w, r, http.StatusOK, creditData{Detail: d, Notice: creditNotices[q.Get("done")]}, errs)
}

// postFind turns an exact email into the account page. The email stays in the
// request body.
func (h *Page) postFind(w http.ResponseWriter, r *http.Request) {
	if !h.CSRFForm(w, r) {
		return
	}
	u, found, err := h.svc.UserByEmail(r.Context(), r.PostFormValue("email"))
	if err != nil {
		h.creditFailed(w, r, err)
		return
	}
	if !found {
		h.renderCredit(w, r, http.StatusNotFound, creditData{EmailError: "No account has exactly this email."}, nil)
		return
	}
	http.Redirect(w, r, menu.PathCredit+"?"+url.Values{"user": {u.ID}}.Encode(), http.StatusSeeOther)
}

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
	res, err := h.svc.Adjust(r.Context(), a.user.ID, a.amount, a.form.Note, nonce, h.Username, httpx.RequestIDFrom(r.Context()))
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
