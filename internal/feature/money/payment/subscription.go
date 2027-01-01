package payment

// Gói subscription (api.md §19.2, §19.3). Mỗi tài khoản một dòng trong bảng subscriptions.
//
// Luật giữ tiền đúng:
//   - Mỗi kỳ là một "đơn" (order) của cổng thanh toán, thu thành công tối đa một lần: kỳ đầu là
//     "payment:<id>", kỳ sau là "subscription:<id của gói>:<số kỳ>". Số kỳ chỉ tăng.
//   - Thu tiền, đổi gói, ghi kỳ, dòng lịch sử và sự kiện nằm trong MỘT transaction, đọc lại gói ngay trong đó.
//     DB chỉ có một kết nối ghi nên job gia hạn, trang /pay, hủy gói không chen vào giữa nhau được.
//   - Thanh toán mua gói chỉ được quyết định lúc THU: nếu lúc đó user đã có gói rồi thì hủy, không thu.

import (
	"errors"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Statuses of a subscription (api.md §19.3).
const (
	SubscriptionActive   = "active"
	SubscriptionCanceled = "canceled"
	SubscriptionPastDue  = "past_due"
	SubscriptionExpired  = "expired"
)

// Ids of the plans.
const (
	PlanMonthly = "monthly"
	PlanYearly  = "yearly"
)

const (
	subscriptionOrderPrefix = "subscription:"
	// noticeSubscribed is why a plan payment was closed without charging.
	noticeSubscribed = "already_subscribed"
)

var (
	// ErrSubscriptionExists means the account already has this plan or a
	// bigger one.
	ErrSubscriptionExists = errors.New("payment: already subscribed")
	// ErrNoSubscription means there is no plan the action applies to.
	ErrNoSubscription = errors.New("payment: no active subscription")
	// ErrPaymentRequired means the bigger plan has to be bought.
	ErrPaymentRequired = errors.New("payment: the plan has to be bought")
	// ErrUnknownPlan means there is no plan with this id.
	ErrUnknownPlan = errors.New("payment: unknown plan")
)

// statusAt is the status of sub at now: a canceled plan is over when its
// period is, the job writes "expired" a little later.
func statusAt(sub db.Subscription, now time.Time) string {
	if sub.Status == SubscriptionCanceled && now.UnixMilli() >= sub.PeriodEnd {
		return SubscriptionExpired
	}
	return sub.Status
}

// owedPlan is the plan of the next period.
func owedPlan(sub db.Subscription) string {
	if sub.NextPlanID != "" {
		return sub.NextPlanID
	}
	return sub.PlanID
}

// What buying a plan does (api.md §19.2, the table).
type purchase int

const (
	purchaseStart  purchase = iota // a new run of the plan
	purchaseRepay                  // the owed period, with a new card
	purchaseRefuse                 // subscription_exists
)

func decidePurchase(sub db.Subscription, found bool, planID string, now time.Time) purchase {
	if !found || statusAt(sub, now) == SubscriptionExpired {
		return purchaseStart
	}
	if sub.Status == SubscriptionPastDue && owedPlan(sub) == planID {
		return purchaseRepay
	}
	if sub.PlanID == PlanMonthly && planID == PlanYearly {
		return purchaseStart // upgrade at once, the rest of the month is not given back
	}
	return purchaseRefuse
}
