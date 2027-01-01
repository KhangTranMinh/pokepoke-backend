package payment

// Câu chữ của trang /pay, tiếng Việt và tiếng Anh.

import (
	_ "embed" // pay.html, pay.css
	"net/http"
	"strings"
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
