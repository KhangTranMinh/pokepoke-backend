package tests_test

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/seed"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
)

func TestDialogs_EveryTargetHasTheMarkedPartAndAPolicyThatAllowsItsImages(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	seed.Dialogs(t, e, c)
	lists := []string{"/admin/release/flags", "/admin/operations/quizzes", "/admin/operations/rewards", "/admin/operations/rewards?q=char", "/admin/money/cards", "/admin/money/transactions",
		"/admin/money/subscriptions", "/admin/monitor/logs", "/admin/crm/segments", "/admin/crm/campaigns"}
	images := regexp.MustCompile(`<img[^>]* src="(https?://[^/"]+)`)
	for _, list := range lists {
		page := e.Do(http.MethodGet, list, nil, server.Cookie(c))
		policy := page.Header().Get("Content-Security-Policy")
		links := server.DialogLink.FindAllStringSubmatch(page.Body.String(), -1)
		if len(links) == 0 {
			t.Errorf("%s opens nothing in a dialog", list)
		}
		for _, m := range links {
			target := html.UnescapeString(m[1])
			body := e.Get(t, c, target)
			if !strings.Contains(body, "data-dialog-content") {
				t.Errorf("%s -> %s has no marked part", list, target)
			}
			// The policy of the page under the dialog is the one that counts.
			for _, img := range images.FindAllStringSubmatch(body, -1) {
				if !strings.Contains(policy, img[1]) && !strings.HasPrefix(server.BaseURL, img[1]) {
					t.Errorf("%s -> %s: image of %s is blocked by %q", list, target, img[1], policy)
				}
				if !strings.Contains(policy, "img-src") {
					t.Errorf("%s -> %s: no img-src in %q", list, target, policy)
				}
			}
		}
	}
}

func TestDialogs_EveryStepOfAChangeHasTheMarkedPart(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	seed.Dialogs(t, e, c)
	token := e.CSRF(t, c)
	quizID := strconv.FormatInt(e.QuizList(t)[0].ID, 10)
	for name, step := range map[string]struct {
		path   string
		form   []string
		status int
	}{
		"flag review":      {"/admin/release/flags", []string{"key", "quiz", "enabled", "on", "android", "on", "min_android", "0.0.0", "min_ios", "0.0.0", "percent", "50"}, 200},
		"flag refused":     {"/admin/release/flags", []string{"key", "quiz", "min_android", "0.0.0", "min_ios", "0.0.0", "percent", "500"}, 400},
		"listed user":      {"/admin/release/flags/users", []string{"key", "quiz", "email", "ash.ketchum@example.com"}, 200},
		"unknown email":    {"/admin/release/flags/users", []string{"key", "quiz", "email", "nobody@example.com"}, 404},
		"credit review":    {"/admin/money/credit", []string{"user_id", seed.FlagUser, "operation", "add", "amount", "5", "note", "gift"}, 200},
		"credit refused":   {"/admin/money/credit", []string{"user_id", seed.FlagUser, "operation", "add", "amount", "0", "note", "gift"}, 400},
		"app review":       {"/admin/release/app-versions", []string{"platform", "android", "min", "1.0.0", "latest", "", "url", ""}, 200},
		"app refused":      {"/admin/release/app-versions", []string{"platform", "android", "min", "x", "latest", "", "url", ""}, 400},
		"card review":      {"/admin/money/cards", []string{"id", "1", "operation", "topup", "amount", "1000"}, 200},
		"card refused":     {"/admin/money/cards", []string{"id", "1", "operation", "topup", "amount", "0"}, 400},
		"reward stock":     {"/admin/operations/rewards/stock", []string{"id", "1", "operation", "add", "amount", "2"}, 200},
		"reward too low":   {"/admin/operations/rewards/stock", []string{"id", "1", "operation", "remove", "amount", "9"}, 400},
		"reward switch":    {"/admin/operations/rewards/switch", []string{"id", "1", "to", "on"}, 200},
		"reward edit":      {"/admin/operations/rewards/edit", []string{"id", "1", "name", "Zard", "rarity", "rare", "price", "300"}, 200},
		"quiz switch":      {"/admin/operations/quizzes/switch", []string{"id", quizID, "to", "on"}, 200},
		"test account":     {"/admin/money/subscriptions", []string{"user", seed.FlagUser, "value", "on"}, 200},
		"refund review":    {"/admin/money/transactions", []string{"id", seed.SaleA}, 200},
		"segment deletion": {"/admin/crm/segments/delete", []string{"id", "1"}, 200},
	} {
		form := url.Values{"csrf": {token}}
		for i := 0; i < len(step.form); i += 2 {
			form.Set(step.form[i], step.form[i+1])
		}
		code, body, _ := e.Post(c, step.path, form)
		if code != step.status || !strings.Contains(body, "data-dialog-content") {
			t.Errorf("%s: status %d (want %d), marked part %v", name, code, step.status, strings.Contains(body, "data-dialog-content"))
		}
		if strings.Contains(step.path, "/admin/") && code == http.StatusOK && !strings.Contains(body, " data-cancel>") {
			t.Errorf("%s: the review has no Cancel", name)
		}
	}
}

// Without the script every control is a plain link or a form with its own action.
func TestDialogs_EverythingMarkedStillWorksAsAPage(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	seed.Dialogs(t, e, c)
	marked := regexp.MustCompile(`<(a|form)\b[^>]*\sdata-dialog[\s>][^>]*`)
	for _, path := range []string{"/admin/release/flags", "/admin/release/flags?key=quiz", "/admin/release/app-versions", "/admin/operations/quizzes", "/admin/operations/rewards", "/admin/operations/rewards?id=1",
		"/admin/money/cards?id=1", "/admin/money/transactions?id=" + seed.SaleA, "/admin/money/subscriptions?user=" + seed.FlagUser, "/admin/money/credit?user=" + seed.FlagUser, "/admin/crm/segments"} {
		body := e.Get(t, c, path)
		found := marked.FindAllString(body, -1)
		if len(found) == 0 {
			t.Errorf("%s: nothing is marked", path)
		}
		for _, tag := range found {
			if strings.HasPrefix(tag, "<a ") && !strings.Contains(tag, `href="/admin/`) {
				t.Errorf("%s: link without a page: %s", path, tag)
			}
			if strings.HasPrefix(tag, "<form ") && (!strings.Contains(tag, `action="/admin/`) || !strings.Contains(tag, `method="`)) {
				t.Errorf("%s: form without action or method: %s", path, tag)
			}
		}
	}
	// A page that reloads itself never has a dialog.
	if body := e.Get(t, c, "/admin/monitor/overview"); !strings.Contains(body, `http-equiv="refresh"`) || marked.MatchString(body) {
		t.Error("the overview reloads itself, so it must not open dialogs")
	}
}
