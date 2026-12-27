package push

// Phân loại lỗi FCM. Tin theo topic thử lại mọi lỗi không phải ErrPermanent (push_sends chặn trùng theo mốc). Tin
// theo token chỉ được thử lại khi chắc chắn chưa gửi (ErrNotSent); lỗi không rõ kết quả thì thôi.

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"

	"golang.org/x/oauth2"
	"google.golang.org/api/googleapi"
)

// classify turns an error of messages:send into the sentinels of this package:
//   - ErrDeadToken: the token is unregistered or is not a token at all;
//   - ErrPermanent: any other 4xx (payload, project, credentials), a
//     configuration problem that retrying as it is can not fix;
//   - ErrNotSent: 429, 503, or the request never left this server;
//   - anything else: nobody knows whether it was delivered.
func classify(err error, toToken bool) error {
	var gerr *googleapi.Error
	if errors.As(err, &gerr) {
		switch {
		case toToken && deadToken(gerr):
			return fmt.Errorf("fcm answered %d: %w", gerr.Code, ErrDeadToken)
		case gerr.Code == http.StatusTooManyRequests || gerr.Code == http.StatusServiceUnavailable:
			return fmt.Errorf("fcm answered %d: %w", gerr.Code, ErrNotSent)
		case gerr.Code >= 400 && gerr.Code < 500:
			return fmt.Errorf("fcm answered %d: %w: %w", gerr.Code, ErrPermanent, err)
		}
		return fmt.Errorf("fcm send: %w", err)
	}
	var op *net.OpError
	var oauth *oauth2.RetrieveError
	if errors.As(err, &op) && op.Op == "dial" || errors.As(err, &oauth) {
		return fmt.Errorf("fcm not reached: %w: %w", ErrNotSent, err)
	}
	return fmt.Errorf("fcm send: %w", err)
}

// deadToken: errorCode UNREGISTERED in the details, or the 400 FCM gives for a
// string that is not a registration token. A 404 without it is a wrong project.
func deadToken(e *googleapi.Error) bool {
	for _, d := range e.Details {
		if m, ok := d.(map[string]any); ok && m["errorCode"] == "UNREGISTERED" {
			return true
		}
	}
	return e.Code == http.StatusBadRequest && strings.Contains(e.Message, "not a valid FCM registration token")
}
