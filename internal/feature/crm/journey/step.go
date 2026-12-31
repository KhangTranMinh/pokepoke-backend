// Package journey answers where users go (docs/design.md §13.8): the timeline of
// one account, the flow between screens and events, and funnels. It only reads
// events, except for the demo data of local and dev.
package journey

// Định nghĩa dùng chung của cả ba cách xem (và của nhóm user, chiến dịch sau này):
//   - "bước" (step) = một tên sự kiện, riêng screen_viewed tách theo màn ("screen:home"), sự kiện thanh toán
//     chọn được theo loại ("payment_created:subscription_purchase");
//   - "lượt dùng" (visit) = cùng phiên (sessionId) và cùng bản cài; ngày tính theo giờ VN.

import (
	"slices"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
)

// Zone is the zone of the days of every filter and time on the page: Vietnam,
// like the quiz's daily limit.
var Zone = time.FixedZone("UTC+7", 7*60*60)

const screenPrefix = "screen:"

// ScreenStep is the step of viewing screen.
func ScreenStep(screen string) string { return screenPrefix + screen }

// stepOf is the step an event shows as.
func stepOf(name, detail string) string {
	if name == events.ScreenViewed {
		return screenPrefix + detail
	}
	return name
}

// matches reports whether an event is the step: its step, or "name:kind".
func matches(step, name, detail string) bool {
	if rest, ok := strings.CutPrefix(step, screenPrefix); ok {
		return name == events.ScreenViewed && detail == rest
	}
	if n, kind, ok := strings.Cut(step, ":"); ok {
		return name == n && detail == kind
	}
	return step == name
}

// eventName is the event name a step is about.
func eventName(step string) string {
	if strings.HasPrefix(step, screenPrefix) {
		return events.ScreenViewed
	}
	n, _, _ := strings.Cut(step, ":")
	return n
}

// Label is a step in words.
func Label(step string) string {
	if s, ok := strings.CutPrefix(step, screenPrefix); ok {
		return "screen " + s
	}
	if n, kind, ok := strings.Cut(step, ":"); ok {
		switch kind {
		case payment.KindSubscriptionPurchase:
			return n + " (plan)"
		case payment.KindSubscriptionRenewal:
			return n + " (renewal)"
		case payment.KindTopUpPurchase:
			return n + " (top-up)"
		}
		return n + " (" + kind + ")"
	}
	return step
}

var kindSteps = map[string][]string{
	events.PaymentCreated:   {payment.KindSubscriptionPurchase, payment.KindTopUpPurchase},
	events.PaymentSucceeded: {payment.KindSubscriptionPurchase, payment.KindSubscriptionRenewal, payment.KindTopUpPurchase},
	events.PaymentFailed:    {payment.KindSubscriptionPurchase, payment.KindSubscriptionRenewal, payment.KindTopUpPurchase},
}

// Steps lists every step that can be chosen: events first, then screens.
func Steps() []string {
	var out []string
	for _, n := range events.Names() {
		if n == events.ScreenViewed {
			continue
		}
		out = append(out, n)
		for _, k := range kindSteps[n] {
			out = append(out, n+":"+k)
		}
	}
	screens := events.Screens()
	slices.Sort(screens)
	for _, s := range screens {
		out = append(out, ScreenStep(s))
	}
	return out
}

// ReadyFunnel is one of the funnels of idea-crm.md §2.
type ReadyFunnel struct {
	Key, Name string
	Steps     []string
}

// ReadyFunnels lists the three ready-made funnels.
func ReadyFunnels() []ReadyFunnel {
	return []ReadyFunnel{
		{"redeem", "Redeem a reward", []string{ScreenStep("rewards"), events.CartAdded, ScreenStep("cart"), events.RewardRedeemed}},
		{"plan", "Buy a plan", []string{ScreenStep("subscription"), events.PaymentCreated + ":" + payment.KindSubscriptionPurchase, events.SubscriptionStarted}},
		{"newuser", "New user", []string{events.AppOpened, events.LoggedIn, events.QuizAnswered, events.ChatbotAsked}},
	}
}

// StepEvent says which events a step is: their name and, when only some of
// them count, the property key ("screen" or "kind") and its value.
func StepEvent(step string) (name, key, value string) {
	if screen, ok := strings.CutPrefix(step, screenPrefix); ok {
		return events.ScreenViewed, "screen", screen
	}
	if name, kind, ok := strings.Cut(step, ":"); ok {
		return name, "kind", kind
	}
	return step, "", ""
}
