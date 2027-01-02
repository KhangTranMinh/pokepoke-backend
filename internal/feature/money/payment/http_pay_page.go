package payment

// Trang trả tiền /pay/{mã} (design.md §13.6, api.md §19.5): HTML dựng ở server, không JavaScript, mở trong trình
// duyệt của máy (Custom Tab / SFSafariViewController), không đăng nhập.
//
//   - Mã trong URL là "chìa khóa" duy nhất; DB chỉ giữ SHA-256. Log ghi /pay/*** (httpx.LogPath, Caddy).
//   - Mọi POST trả 303 về chính trang đó (Location "?", không nhắc lại mã), nên tải lại không gửi lại form.
//   - Trang KHÔNG biết gì về app: không deeplink, không scheme, không tên app.
//   - Không ô nào được điền lại thứ người dùng đã gõ. Ngoài prod, form có thể điền sẵn thẻ thử (testcards.go).

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	_ "embed" // pay.html, pay.css
	"encoding/base64"
	"errors"
	"html/template"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/text"
)

const (
	pagePrefix = "/pay/"
	// PagePostsPerMinute is the limit of forms sent to the page, per IP.
	PagePostsPerMinute = 30
)

// Views of the page.
const (
	viewCard       = "card"
	viewCode       = "code"
	viewProcessing = PaymentProcessing
	viewSucceeded  = PaymentSucceeded
	viewCanceled   = PaymentCanceled
	viewExpired    = PaymentExpired
	viewError      = "error"
)

var (
	//go:embed templates/pay.html
	pageHTML string
	//go:embed templates/pay.css
	pageCSS string

	pageTemplate = template.Must(template.New("pay").Parse(pageHTML))

	// pagePolicy allows nothing but the one inline stylesheet and forms to
	// this origin.
	pagePolicy = func() string {
		sum := sha256.Sum256([]byte(pageCSS))
		return "default-src 'none'; style-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) +
			"'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
	}()
)

// pageData fills pay.html.
type pageData struct {
	T       pageText
	CSS     template.CSS
	View    string
	Amount  string
	Product string
	Added   string
	Message string // why the last try did not pay
	Tries   string
	Reason  string // of viewCanceled, or the text of viewError
	Reload  bool   // viewError: offer to load the page again
	CSRF    string
	Version int64 // wrong tries when the form was made

	Cards  []testCard // offered to fill in; none on prod
	Picked testCard   // typed into the card form
	Code   string     // typed into the code form
}

// PayPage serves /pay/{token}.
type PayPage struct {
	svc        *Service
	cards      TestCards
	origin     string
	trustProxy bool
	limiter    *httpx.RateLimiter
	log        *slog.Logger
}

// NewPayPage builds the payment page of svc. cards are offered to fill in the
// form; nil (prod) offers none.
func NewPayPage(svc *Service, cards TestCards, trustProxy bool, clk clock.Clock, log *slog.Logger) *PayPage {
	origin := svc.cfg.BaseURL
	if u, err := url.Parse(origin); err == nil {
		origin = u.Scheme + "://" + u.Host
	}
	return &PayPage{svc: svc, cards: cards, origin: origin, trustProxy: trustProxy, limiter: &httpx.RateLimiter{Clock: clk}, log: log}
}

// Register adds the routes to mux.
func (pg *PayPage) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+pagePrefix+"{token}", pg.secured(pg.show))
	mux.HandleFunc("POST "+pagePrefix+"{token}", pg.secured(pg.submit))
}

func (pg *PayPage) secured(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", pagePolicy)
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Robots-Tag", "noindex, nofollow")
		next(w, r)
	}
}

func (pg *PayPage) render(w http.ResponseWriter, r *http.Request, status int, d pageData) {
	d.CSS = template.CSS(pageCSS) //nolint:gosec // our own embedded stylesheet
	var buf bytes.Buffer
	if err := pageTemplate.Execute(&buf, d); err != nil {
		pg.log.ErrorContext(r.Context(), "payment page: render failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes()) // a failed write means the client went away
}

// refuse shows a page with a message and nothing to fill in.
func (pg *PayPage) refuse(w http.ResponseWriter, r *http.Request, status int, message func(pageText) string, reload bool) {
	t := language(r)
	pg.render(w, r, status, pageData{T: t, View: viewError, Reason: message(t), Reload: reload})
}

// find loads the payment of the link, or answers with the page that says why not.
func (pg *PayPage) find(w http.ResponseWriter, r *http.Request) (db.Payment, bool) {
	p, err := pg.svc.byToken(r.Context(), r.PathValue("token"))
	switch {
	case errors.Is(err, ErrPaymentNotFound):
		pg.refuse(w, r, http.StatusNotFound, func(t pageText) string { return t.NotFound }, false)
	case err != nil:
		pg.broken(w, r, err)
	default:
		return p, true
	}
	return db.Payment{}, false
}

func (pg *PayPage) broken(w http.ResponseWriter, r *http.Request, err error) {
	pg.log.ErrorContext(r.Context(), "payment page failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
	pg.refuse(w, r, http.StatusInternalServerError, func(t pageText) string { return t.Broken }, true)
}

// csrfToken is bound to the link: only who has it can build the form.
func csrfToken(token string) string {
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte("pay-csrf"))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// sameOrigin rejects what a browser says comes from elsewhere. With
// Referrer-Policy: no-referrer a browser sends "Origin: null" for our own form,
// so null decides nothing; the CSRF field is checked as well.
func (pg *PayPage) sameOrigin(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
	default:
		return false
	}
	o := r.Header.Get("Origin")
	return o == "" || o == "null" || o == pg.origin
}

func count(format string, n int64) string {
	return strings.Replace(format, "%d", strconv.FormatInt(n, 10), 1)
}

func (pg *PayPage) show(w http.ResponseWriter, r *http.Request) {
	p, ok := pg.find(w, r)
	if !ok {
		return
	}
	t := language(r)
	d := pageData{
		T: t, View: p.Status, Amount: text.VND(p.AmountVND), Product: count(t.Product, p.Credits),
		Added: count(t.CreditAdded, p.Credits), CSRF: csrfToken(r.PathValue("token")), Version: p.Failures,
	}
	if p.Kind != KindTopUpPurchase {
		d.Product, d.Added = t.Plans[p.ProductID], t.PlanOn
	}
	switch {
	case p.Status == PaymentCanceled && p.Notice == noticeSubscribed:
		d.Reason = t.AlreadySubscribed
	case p.Status == PaymentCanceled && p.Failures > MaxFailures:
		d.Reason = t.TooMany
	}
	if p.Status == PaymentPending {
		d.View = viewCard
		if p.CardID != 0 {
			d.View = viewCode
		}
		switch {
		case p.Notice != "":
			d.Message = t.Errors[p.Notice]
		case p.FailureCode != "":
			d.Message = t.Errors[p.FailureCode]
			if d.Message == "" {
				d.Message = t.Errors[""]
			}
		}
		if p.Failures > 0 {
			d.Tries = count(t.TriesLeft, MaxFailures+1-p.Failures)
		}
	}
	pg.offerCards(r, p, &d)
	pg.render(w, r, http.StatusOK, d)
}

func (pg *PayPage) submit(w http.ResponseWriter, r *http.Request) {
	if wait, ok := pg.limiter.Allow(httpx.ClientIP(r, pg.trustProxy), PagePostsPerMinute); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
		pg.refuse(w, r, http.StatusTooManyRequests, func(t pageText) string { return t.RateLimited }, true)
		return
	}
	forbidden := func() {
		pg.refuse(w, r, http.StatusForbidden, func(t pageText) string { return t.Forbidden }, true)
	}
	if !pg.sameOrigin(r) {
		forbidden()
		return
	}
	p, ok := pg.find(w, r)
	if !ok {
		return
	}
	// The error of ParseForm may quote the body, so it is not logged.
	if r.ParseForm() != nil || !hmac.Equal([]byte(r.PostFormValue("csrf")), []byte(csrfToken(r.PathValue("token")))) {
		forbidden()
		return
	}
	seen, err := strconv.ParseInt(r.PostFormValue("v"), 10, 64)
	if err != nil || seen < 0 {
		seen = math.MaxInt64 // matches nothing
	}
	switch r.PostFormValue("action") {
	case "card":
		err = pg.svc.PayWithCard(r.Context(), p, seen, Details{
			Number: r.PostFormValue("number"), Holder: r.PostFormValue("holder"),
			Expiry: r.PostFormValue("expiry"), CVV: r.PostFormValue("cvv"),
		})
	case "code":
		err = pg.svc.PayWithCode(r.Context(), p, seen, r.PostFormValue("code"))
	case "other":
		err = pg.svc.ChangeCard(r.Context(), p)
	case "cancel":
		err = pg.svc.Cancel(r.Context(), p)
	default:
		err = nil
	}
	if err != nil {
		pg.broken(w, r, err)
		return
	}
	// "?" is this very address: the code is not written in a response header.
	w.Header().Set("Location", "?")
	w.WriteHeader(http.StatusSeeOther)
}
