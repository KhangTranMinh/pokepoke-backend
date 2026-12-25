package flags

// Danh sách cờ khai báo trong code. Thêm tính năng mới: thêm hằng số + một dòng ở definitions,
// không cần migration. Cờ chưa lưu ở /admin/features là tắt.

// Feature keys (docs/api.md §13.1).
const (
	CreditBalance     = "credit_balance"
	EventTracking     = "event_tracking"
	CrossPlatformDemo = "cross_platform_demo"
	Quiz              = "quiz"
	Chatbot           = "chatbot"
	Rewards           = "rewards"
	Collection        = "collection"
	Topup             = "topup"
	Subscription      = "subscription"
	Appearance        = "appearance"
	InApp             = "inapp"
)

// Definition is a declared feature flag.
type Definition struct {
	Key         string
	Description string // what switching it off does (shown at /admin/features)
}

var definitions = []Definition{
	{CreditBalance, "Credit balance line in the app. Off only hides it; no API is refused."},
	{EventTracking, "Usage events from the app. Off refuses POST /v1/events."},
	{CrossPlatformDemo, "Cross-platform demo screen. No API."},
	{Quiz, "Quiz. Off refuses /v1/quizzes/*."},
	{Chatbot, "Chatbot. Off refuses /v1/chat*."},
	{Rewards, "Reward shop. Off refuses /v1/rewards, the cart and checkout."},
	{Collection, "Reward collection. Off refuses GET /v1/me/rewards."},
	{Topup, "Selling credit top-ups. Off refuses new top-up payments."},
	{Subscription, "Selling subscriptions. Off refuses new subscription payments and plan changes."},
	{Appearance, "Avatar, frame, theme, icon. Off refuses PUT /v1/me/appearance."},
	{InApp, "In-app messages. Off returns an empty list and no pending header."},
}

// Definitions returns the declared flags in their fixed order.
func Definitions() []Definition { return append([]Definition(nil), definitions...) }

// Lookup returns the definition of key; false for an unknown key.
func Lookup(key string) (Definition, bool) {
	for _, d := range definitions {
		if d.Key == key {
			return d, true
		}
	}
	return Definition{}, false
}
