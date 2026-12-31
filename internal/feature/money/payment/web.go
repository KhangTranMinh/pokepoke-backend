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

// pageText is what the page says in one language.
type pageText struct {
	Lang, Title, TestNotice, TestDetail, Amount, Product, Number, NumberHint, Holder, Expiry, CVV, Pay, Cancel string
	CodeTitle, CodeHint, Code, Confirm, OtherCard, Processing, Refreshes, Succeeded, CreditAdded, Canceled     string
	TooMany, Expired, Close, TriesLeft, NotFound, Forbidden, Reload, RateLimited, Broken                       string
	PlanOn, AlreadySubscribed, PickCard, Balance, Back                                                         string
	CardResults                                                                                                map[Behaviour]string
	Plans                                                                                                      map[string]string // by plan id
	Errors                                                                                                     map[string]string
}

var pageTexts = map[string]pageText{
	"en": { //nolint:gosec // labels of the form, not credentials
		Lang: "en", Title: "Test payment", TestNotice: "Simulated payment. Never enter a real card.",
		TestDetail: "No money is taken. Only test cards starting with 9999 work.",
		Amount:     "Amount", Product: "%d credit", Number: "Test card number", NumberHint: "Starts with 9999",
		Holder: "Name on the card", Expiry: "Expiry (MM/YY)", CVV: "CVV", Pay: "Pay", Cancel: "Cancel payment",
		CodeTitle: "One-time code", CodeHint: "Enter the code of this test card.", Code: "Code", Confirm: "Confirm",
		OtherCard: "Use another card", Processing: "Processing your payment…", Refreshes: "This page refreshes by itself.",
		Succeeded: "Payment successful", CreditAdded: "%d credit added.", Canceled: "Payment canceled",
		TooMany: "Too many wrong tries.", Expired: "This payment has expired",
		Close: "You can close this page to return to the app.", TriesLeft: "Tries left: %d",
		NotFound: "This payment link is not valid.", Forbidden: "The form could not be verified.", Reload: "Reload the page",
		RateLimited: "Too many tries. Wait a moment, then reload.", Broken: "Something went wrong. Reload the page to check the payment.",
		PlanOn: "Your plan is now active.", AlreadySubscribed: "You already have this plan. Nothing was charged.",
		PickCard: "Choose a test card", Balance: "Balance", Back: "Close",
		CardResults: map[Behaviour]string{
			BehaviourSuccess: "Succeeds while the balance lasts", BehaviourDeclined: "Always declined", BehaviourExpired: "Card expired",
			BehaviourOTP: "Asks for a one-time code", BehaviourSlow: "Slow, about 10 seconds", BehaviourRenewalDeclined: "Pays now, renewals are declined",
		},
		Plans: map[string]string{PlanMonthly: "Monthly plan", PlanYearly: "Yearly plan"},
		Errors: map[string]string{
			noticeNotTestCard: "Only test cards starting with 9999 are accepted.", noticeWrongCard: "The card details are not correct.",
			noticeCodeRequired: "Enter the code.", FailureCardDeclined: "The card was declined.",
			FailureInsufficientFunds: "There is not enough money on the card.", FailureCardExpired: "The card has expired.",
			FailureOTP: "The code is wrong.", "": "Payment failed.",
		},
	},
	"vi": { //nolint:gosec // labels of the form, not credentials
		Lang: "vi", Title: "Thanh toán thử", TestNotice: "Mô phỏng, không nhập thẻ thật.",
		TestDetail: "Không trừ tiền thật. Chỉ dùng được thẻ thử bắt đầu bằng 9999.",
		Amount:     "Số tiền", Product: "%d credit", Number: "Số thẻ thử", NumberHint: "Bắt đầu bằng 9999",
		Holder: "Tên trên thẻ", Expiry: "Ngày hết hạn (MM/YY)", CVV: "CVV", Pay: "Thanh toán", Cancel: "Hủy thanh toán",
		CodeTitle: "Mã OTP", CodeHint: "Nhập mã của thẻ thử này.", Code: "Mã", Confirm: "Xác nhận",
		OtherCard: "Dùng thẻ khác", Processing: "Đang xử lý thanh toán…", Refreshes: "Trang tự tải lại.",
		Succeeded: "Thanh toán thành công", CreditAdded: "Đã cộng %d credit.", Canceled: "Đã hủy thanh toán",
		TooMany: "Bạn đã thử sai quá nhiều lần.", Expired: "Thanh toán đã hết hạn",
		Close: "Bạn có thể đóng trang này để quay lại ứng dụng.", TriesLeft: "Còn %d lần thử",
		NotFound: "Liên kết thanh toán không đúng.", Forbidden: "Không xác minh được biểu mẫu.", Reload: "Tải lại trang",
		RateLimited: "Bạn thử quá nhanh. Đợi một chút rồi tải lại.", Broken: "Có lỗi xảy ra. Tải lại trang để xem thanh toán.",
		PlanOn: "Gói của bạn đã được bật.", AlreadySubscribed: "Bạn đã có gói này. Không trừ tiền.",
		PickCard: "Chọn thẻ thử", Balance: "Số dư", Back: "Đóng",
		CardResults: map[Behaviour]string{
			BehaviourSuccess: "Thành công khi còn đủ tiền", BehaviourDeclined: "Luôn bị từ chối", BehaviourExpired: "Thẻ hết hạn",
			BehaviourOTP: "Hỏi mã OTP", BehaviourSlow: "Chậm, khoảng 10 giây", BehaviourRenewalDeclined: "Trả lần này được, gia hạn bị từ chối",
		},
		Plans: map[string]string{PlanMonthly: "Gói tháng", PlanYearly: "Gói năm"},
		Errors: map[string]string{
			noticeNotTestCard: "Chỉ nhận thẻ thử bắt đầu bằng 9999.", noticeWrongCard: "Thông tin thẻ không đúng.",
			noticeCodeRequired: "Hãy nhập mã.", FailureCardDeclined: "Thẻ bị từ chối.",
			FailureInsufficientFunds: "Thẻ không đủ tiền.", FailureCardExpired: "Thẻ đã hết hạn.",
			FailureOTP: "Mã không đúng.", "": "Thanh toán không thành công.",
		},
	},
}

// language picks vi or en from Accept-Language, in the order the browser wrote
// them; en when it names neither.
func language(r *http.Request) pageText {
	for _, part := range strings.Split(r.Header.Get("Accept-Language"), ",") {
		tag, _, _ := strings.Cut(strings.TrimSpace(part), ";")
		tag, _, _ = strings.Cut(strings.ToLower(tag), "-")
		if t, ok := pageTexts[tag]; ok {
			return t
		}
	}
	return pageTexts["en"]
}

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

// Page serves /pay/{token}.
type Page struct {
	svc        *Service
	cards      TestCards
	origin     string
	trustProxy bool
	limiter    *httpx.RateLimiter
	log        *slog.Logger
}

// NewPage builds the payment page of svc. cards are offered to fill in the
// form; nil (prod) offers none.
func NewPage(svc *Service, cards TestCards, trustProxy bool, clk clock.Clock, log *slog.Logger) *Page {
	origin := svc.cfg.BaseURL
	if u, err := url.Parse(origin); err == nil {
		origin = u.Scheme + "://" + u.Host
	}
	return &Page{svc: svc, cards: cards, origin: origin, trustProxy: trustProxy, limiter: &httpx.RateLimiter{Clock: clk}, log: log}
}

// Register adds the routes to mux.
func (pg *Page) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+pagePrefix+"{token}", pg.secured(pg.show))
	mux.HandleFunc("POST "+pagePrefix+"{token}", pg.secured(pg.submit))
}

func (pg *Page) secured(next http.HandlerFunc) http.HandlerFunc {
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

func (pg *Page) render(w http.ResponseWriter, r *http.Request, status int, d pageData) {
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
func (pg *Page) refuse(w http.ResponseWriter, r *http.Request, status int, message func(pageText) string, reload bool) {
	t := language(r)
	pg.render(w, r, status, pageData{T: t, View: viewError, Reason: message(t), Reload: reload})
}

// find loads the payment of the link, or answers with the page that says why not.
func (pg *Page) find(w http.ResponseWriter, r *http.Request) (db.Payment, bool) {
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

func (pg *Page) broken(w http.ResponseWriter, r *http.Request, err error) {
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
func (pg *Page) sameOrigin(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
	default:
		return false
	}
	o := r.Header.Get("Origin")
	return o == "" || o == "null" || o == pg.origin
}

// vnd writes an amount as 99.000đ.
func vnd(v int64) string {
	s := strconv.FormatInt(v, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "." + s[i:]
	}
	return s + "đ"
}

func count(format string, n int64) string {
	return strings.Replace(format, "%d", strconv.FormatInt(n, 10), 1)
}

func (pg *Page) show(w http.ResponseWriter, r *http.Request) {
	p, ok := pg.find(w, r)
	if !ok {
		return
	}
	t := language(r)
	d := pageData{
		T: t, View: p.Status, Amount: vnd(p.AmountVND), Product: count(t.Product, p.Credits),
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

func (pg *Page) submit(w http.ResponseWriter, r *http.Request) {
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
