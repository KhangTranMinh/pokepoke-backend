// Package httpx holds HTTP middleware and response helpers shared by all
// handlers. Error responses follow docs/api.md §7.
package httpx

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
)

// Error codes from docs/api.md §7 used by this package.
//
// Các code này là hợp đồng với app: app phân nhánh theo `error.code`, không theo message.
// Bảng đầy đủ: docs/api.md §7.
const (
	CodeInvalidBody      = "invalid_body"
	CodeInvalidParameter = "invalid_parameter"
	CodeNotFound         = "not_found"
	CodePayloadTooLarge  = "payload_too_large"
	CodeInternalError    = "internal_error"
	CodeNotReady         = "not_ready"

	CodeUnauthorized          = "unauthorized"
	CodeTokenExpired          = "token_expired"
	CodeInvalidGoogleToken    = "invalid_google_token"
	CodeAccountConflict       = "account_conflict"
	CodeReauthFailed          = "reauth_failed"
	CodeFavouriteLimitReached = "favourite_limit_reached"
	CodeInvalidDisplayName    = "invalid_display_name"
	CodeRateLimited           = "rate_limited"
	CodeUpdateRequired        = "update_required"
	CodeFeatureDisabled       = "feature_disabled"
	CodeQuizAlreadyAnswered   = "quiz_already_answered"
	CodeQuizDailyLimit        = "quiz_daily_limit"
	CodeInsufficientCredit    = "insufficient_credit"
	CodeRewardOwned           = "reward_owned"
	CodeCartFull              = "cart_full"
	CodeSubscriptionExists    = "subscription_exists"
	CodeNoActiveSubscription  = "no_active_subscription"
	CodePaymentRequired       = "payment_required"

	CodePokemonNotFound     = "pokemon_not_found"
	CodePlanRequired        = "plan_required"
	CodeUpstreamUnavailable = "upstream_unavailable"
)

// ErrorBody is the JSON shape of every error response.
type ErrorBody struct {
	Error ErrorDetail `json:"error"`
}

// ErrorDetail is the "error" object of docs/api.md §7.
//
// Phần trong dấu `...` là struct tag, giống @SerialName của kotlinx.serialization.
// omitempty = bỏ trường khỏi JSON nếu rỗng. *int là con trỏ: nil nghĩa là "không có", khác với số 0.
type ErrorDetail struct {
	Code         string   `json:"code"`
	Message      string   `json:"message"`
	RequestID    string   `json:"requestId,omitempty"`
	AttemptsLeft *int     `json:"attemptsLeft,omitempty"`
	Fields       []string `json:"fields,omitempty"`
	MinVersion   string   `json:"minVersion,omitempty"`
	UpdateURL    string   `json:"updateUrl,omitempty"`
	Feature      string   `json:"feature,omitempty"`
	ResetsAt     string   `json:"resetsAt,omitempty"`
	RewardIDs    []int64  `json:"rewardIds,omitempty"`
	Balance      *int64   `json:"balance,omitempty"`
	Required     *int64   `json:"required,omitempty"`
	RequiredPlan string   `json:"requiredPlan,omitempty"`
}

// WriteJSON writes v as JSON with the given status.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("write json response", "error", err)
	}
}

// WriteError writes the api.md §7 error body, including the request id.
func WriteError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	WriteErrorDetail(w, r, status, ErrorDetail{Code: code, Message: message})
}

// WriteErrorDetail is WriteError for errors carrying extra fields.
func WriteErrorDetail(w http.ResponseWriter, r *http.Request, status int, d ErrorDetail) {
	d.RequestID = RequestIDFrom(r.Context())
	WriteJSON(w, status, ErrorBody{Error: d})
}

// DecodeJSON decodes the request body into dst. On failure it writes the
// error response (413 payload_too_large when the body limit was hit,
// otherwise 400 invalid_body) and returns false.
//
// Quy ước: trả false nghĩa là ĐÃ ghi response lỗi rồi, handler chỉ việc return.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	err := json.NewDecoder(r.Body).Decode(dst)
	if err == nil {
		return true
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		WriteError(w, r, http.StatusRequestEntityTooLarge, CodePayloadTooLarge, "Request body is too large")
		return false
	}
	WriteError(w, r, http.StatusBadRequest, CodeInvalidBody, "Request body is not valid JSON")
	return false
}
