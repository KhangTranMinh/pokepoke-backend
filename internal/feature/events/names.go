// Package events records what happens in the apps and on the server
// (docs/api.md §15): POST /v1/events for the apps, Record for server code that
// writes an event in the transaction of its action, and the 90 day cleanup.
package events

// Danh sách sự kiện, thuộc tính và tên màn: khai báo ở đây, đúng bảng api.md §15.3 / §15.4. Thêm mới phải sửa
// api.md trước. Tên lạ bị từ chối. Thuộc tính chỉ nhận số, bool hoặc chuỗi dạng mã (không dấu cách, không "@"):
// không để lọt email, token, câu chữ user gõ.

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"sort"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
)

// Sources of an event.
const (
	SourceClient = "client"
	SourceServer = "server"
)

// Events the apps send (api.md §15.3).
const (
	AppOpened    = "app_opened"
	ScreenViewed = "screen_viewed"
	PushOpened   = "push_opened"
)

// Events only the server records (api.md §15.4).
const (
	UserRegistered      = "user_registered"
	LoggedIn            = "logged_in"
	QuizAnswered        = "quiz_answered"
	ChatAsked           = "chat_asked"
	CreditDepleted      = "credit_depleted"
	CartAdded           = "cart_added"
	RewardRedeemed      = "reward_redeemed"
	PaymentCreated      = "payment_created"
	PaymentSucceeded    = "payment_succeeded"
	PaymentFailed       = "payment_failed"
	SubscriptionStarted = "subscription_started"
	SubscriptionRenewed = "subscription_renewed"
	SubscriptionExpired = "subscription_expired"
	InAppShown          = "inapp_shown"
	InAppClicked        = "inapp_clicked"
	InAppDismissed      = "inapp_dismissed"
)

// Screens lists the values of screen_viewed.screen.
func Screens() []string { return slices.Clone(screens) }

// screenDetails is the only screen that may carry a pokemonId.
const screenDetails = "details"

// screens are the values of screen_viewed.screen, of every phase 3 wave.
var screens = []string{
	"onboarding", "login", "home", screenDetails, "favourite", "profile", "sessions", "credit_history", "cross_platform_demo",
	"explore", "quiz", "chat", "rewards", "cart", "collection", "store", "subscription", "transactions", "appearance",
}

// serverProperties are the property keys each server event may carry.
var serverProperties = map[string][]string{
	UserRegistered:      nil,
	LoggedIn:            nil,
	QuizAnswered:        {"result", "credit"},
	ChatAsked:           {"intent"},
	CreditDepleted:      nil,
	CartAdded:           {"rewardId", "price"},
	RewardRedeemed:      {"rewardId", "price"},
	PaymentCreated:      {"kind", "productId"},
	PaymentSucceeded:    {"kind", "productId"},
	PaymentFailed:       {"kind", "productId", "failureCode"},
	SubscriptionStarted: {"planId"},
	SubscriptionRenewed: {"planId"},
	SubscriptionExpired: {"planId"},
	InAppShown:          {"messageId", "campaignId"},
	InAppClicked:        {"messageId", "campaignId"},
	InAppDismissed:      {"messageId", "campaignId"},
}

// Names lists every declared event name, sorted.
func Names() []string {
	out := []string{AppOpened, ScreenViewed, PushOpened}
	for n := range serverProperties {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

var (
	errUnknownEvent      = errors.New("events: unknown event")
	errInvalidProperties = errors.New("events: invalid properties")

	// code is what a text property of a server event may look like.
	code = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)
	// topic is the FCM topic charset (docs/plan.md §10), no longer than 64.
	topic = regexp.MustCompile(`^[A-Za-z0-9_.~%-]{1,64}$`)
)

// clientProperties validates the properties of an event an app sent and returns
// them as the JSON object to store. The error is errUnknownEvent (also for the
// server's own names) or errInvalidProperties.
func clientProperties(name string, raw json.RawMessage) (string, error) {
	if name != AppOpened && name != ScreenViewed && name != PushOpened {
		return "", errUnknownEvent
	}
	props := map[string]json.RawMessage{}
	if len(raw) > 0 && json.Unmarshal(raw, &props) != nil {
		return "", errInvalidProperties
	}
	out := map[string]any{}
	switch name {
	case AppOpened:
	case ScreenViewed:
		var screen string
		if json.Unmarshal(props["screen"], &screen) != nil || !slices.Contains(screens, screen) {
			return "", errInvalidProperties
		}
		out["screen"] = screen
		if v, ok := props["pokemonId"]; ok {
			var id int64
			if screen != screenDetails || json.Unmarshal(v, &id) != nil || id < 1 {
				return "", errInvalidProperties
			}
			out["pokemonId"] = id
		}
	case PushOpened: // exactly one of the two
		var v string
		if len(props) != 1 {
			return "", errInvalidProperties
		}
		if t, ok := props["topic"]; ok {
			if json.Unmarshal(t, &v) != nil || !topic.MatchString(v) {
				return "", errInvalidProperties
			}
			out["topic"] = v
		} else {
			if json.Unmarshal(props["messageId"], &v) != nil {
				return "", errInvalidProperties
			}
			id, ok := httpx.ParseUUID(v)
			if !ok {
				return "", errInvalidProperties
			}
			out["messageId"] = id
		}
	}
	if len(out) != len(props) { // a key the event does not have
		return "", errInvalidProperties
	}
	return encode(out)
}

// recordedProperties checks what server code passes to Record.
func recordedProperties(name string, props map[string]any) (string, error) {
	allowed, ok := serverProperties[name]
	if !ok {
		return "", errUnknownEvent
	}
	for k, v := range props {
		if !slices.Contains(allowed, k) {
			return "", errInvalidProperties
		}
		switch t := v.(type) {
		case bool, int, int64:
		case string:
			if !code.MatchString(t) {
				return "", errInvalidProperties
			}
		default:
			return "", errInvalidProperties
		}
	}
	if props == nil {
		props = map[string]any{}
	}
	return encode(props)
}

func encode(props map[string]any) (string, error) {
	b, err := json.Marshal(props)
	if err != nil {
		return "", errInvalidProperties
	}
	return string(b), nil
}
