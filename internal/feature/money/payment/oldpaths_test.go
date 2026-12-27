package payment_test

import (
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
)

// The paths before B50 stay until both apps have moved (B51 removes them).
func TestOldPaths_AnswerLikeTheNewOnes(t *testing.T) {
	e := newEnv(t, "u1")
	e.flags[flags.Subscription] = true
	id, _ := e.buy("u1", reqA, "credit_100")
	for old, path := range map[string]string{
		"/v1/store":           "/v1/payments/products",
		"/v1/payments/" + id:  "/v1/payments/orders/" + id,
		"/v1/me/transactions": "/v1/payments/transactions",
		"/v1/me/subscription": "/v1/payments/subscription",
	} {
		was, _ := e.api("u1", "GET", old, "")
		now, _ := e.api("u1", "GET", path, "")
		if was.Code != 200 || now.Code != 200 || was.Body.String() != now.Body.String() {
			t.Errorf("%s = %d %s\n%s = %d %s", old, was.Code, was.Body, path, now.Code, now.Body)
		}
		e.wantError("", "GET", old, "", 401, "unauthorized")
	}
	// The same requestId on the old path is the same order.
	if w, _ := e.api("u1", "POST", "/v1/payments", `{"requestId":"`+reqA+`","productId":"credit_100"}`); w.Code != 200 {
		t.Error(w.Code, w.Body)
	}
	for _, action := range []string{"cancel", "resume"} {
		e.wantError("u1", "POST", "/v1/me/subscription/"+action, "", 409, "no_active_subscription")
	}
	e.wantError("u1", "POST", "/v1/me/subscription/plan-change", `{"planId":"monthly"}`, 409, "no_active_subscription")
}
