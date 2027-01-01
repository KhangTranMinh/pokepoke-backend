package tests_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/seed"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
)

func TestMoneyTabs_CarryTheUserIDAndNoEmail(t *testing.T) {
	e := server.NewEnv(t)
	seed.Ash(t, e)
	c := e.Login(t)
	tabs := regexp.MustCompile(`(?s)<nav class="tabs".*?</nav>`)
	for path, active := range map[string]string{"/admin/money/credit": "Credit", "/admin/money/transactions": "Transactions", "/admin/money/subscriptions": "Subscriptions"} {
		if tabs.MatchString(e.Get(t, c, path)) {
			t.Errorf("%s: tabs without a selected account", path)
		}
		nav := tabs.FindString(e.Get(t, c, path+"?user="+seed.FlagUser))
		server.MustContain(t, nav, `href="/admin/money/credit?user=`+seed.FlagUser, `href="/admin/money/transactions?user=`+seed.FlagUser, `href="/admin/money/subscriptions?user=`+seed.FlagUser,
			`class="active" aria-current="page">`+active+`</a>`)
		if strings.Contains(nav, "@") || strings.Contains(nav, "email") {
			t.Errorf("%s: %s", path, nav)
		}
	}
}
