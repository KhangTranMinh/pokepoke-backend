package push

import (
	"bytes"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
)

func TestFCMSender_DeviceTokenErrors(t *testing.T) {
	const fcmError = `"details":[{"@type":"type.googleapis.com/google.firebase.fcm.v1.FcmError","errorCode":"`
	for name, c := range map[string]struct {
		status int
		body   string
		want   error // nil = unknown outcome
	}{
		"unregistered":    {404, `{"error":{"code":404,` + fcmError + `UNREGISTERED"}]}}`, ErrDeadToken},
		"not a token":     {400, `{"error":{"code":400,"message":"The registration token is not a valid FCM registration token"}}`, ErrDeadToken},
		"bad payload":     {400, `{"error":{"code":400,"message":"Invalid value at message.data"}}`, ErrPermanent},
		"wrong project":   {404, `{"error":{"code":404,"message":"Requested entity was not found."}}`, ErrPermanent},
		"sender mismatch": {403, `{"error":{"code":403,` + fcmError + `SENDER_ID_MISMATCH"}]}}`, ErrPermanent},
		"quota":           {429, `{"error":{"code":429}}`, ErrNotSent},
		"unavailable":     {503, `{"error":{"code":503}}`, ErrNotSent},
		"internal":        {500, `{"error":{"code":500}}`, nil},
	} {
		s := newTestSender(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(c.status)
			_, _ = w.Write([]byte(c.body))
		})
		_, err := s.Send(t.Context(), Message{Token: "secret-token", Data: map[string]string{"type": "crm_message"}})
		if err == nil || strings.Contains(err.Error(), "secret-token") {
			t.Fatal(name, err)
		}
		for _, sentinel := range []error{ErrDeadToken, ErrPermanent, ErrNotSent} {
			if errors.Is(err, sentinel) != errors.Is(c.want, sentinel) {
				t.Error(name, err, sentinel)
			}
		}
	}
}

func TestClassify_DialErrorIsSafeToRetry(t *testing.T) {
	dial := &net.OpError{Op: "dial", Err: errors.New("connection refused")}
	read := &net.OpError{Op: "read", Err: errors.New("connection reset")}
	if !errors.Is(classify(dial, true), ErrNotSent) || errors.Is(classify(read, true), ErrNotSent) {
		t.Fatal("only a request that never left may be sent again")
	}
}

func TestLogSender_DoesNotLogTheToken(t *testing.T) {
	var out bytes.Buffer
	s := LogSender{Log: slog.New(slog.NewTextHandler(&out, nil))}
	if _, err := s.Send(t.Context(), Message{Token: "secret-token", Data: map[string]string{"messageId": "m1"}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "m1") || strings.Contains(out.String(), "secret-token") {
		t.Fatal(out.String())
	}
}
