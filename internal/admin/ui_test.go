package admin

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/payment"
)

var (
	ownScript = regexp.MustCompile(`<script src="/admin/static/admin\.js\?v=abc1234" defer></script>`)
	// inlineCode is what the Content-Security-Policy refuses anyway.
	inlineCode = regexp.MustCompile(`<[^>]+\s(on[a-z]+)=|javascript:`)
	dialogLink = regexp.MustCompile(`<a[^>]* href="([^"]+)"[^>]* data-dialog>`)
	sideLink   = regexp.MustCompile(`<li><a href="([^"]+)"( class="active" aria-current="page")?>([^<]+)</a></li>`)
)

// foreignScript reports any script besides the dashboard's own file.
func foreignScript(body string) bool {
	return strings.Contains(ownScript.ReplaceAllString(body, ""), "<script") || inlineCode.MatchString(body)
}

const wantCSP = "default-src 'self'; style-src 'self' 'unsafe-inline'"

func TestMenu_GroupsAndTheActivePageOnEveryPage(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	groups := map[string][]string{
		"Monitor":  {"Overview", "Traffic", "Log", "Push"},
		"Users":    {"Users", "Devices"},
		"CRM":      {"Events", "Journeys", "Segments", "Campaigns"},
		"Features": {"Feature flags", "App versions", "Quizzes", "Chat", "Rewards"},
		"Money":    {"Credit", "Transactions", "Subscriptions", "Test cards"},
	}
	order := []string{"Monitor", "Users", "CRM", "Features", "Money"}
	if len(navigation) != len(order) {
		t.Fatalf("%d groups", len(navigation))
	}
	for i, g := range navigation {
		var labels []string
		for _, item := range g.Items {
			labels = append(labels, item.Label)
		}
		if g.Title != order[i] || !slices.Equal(labels, groups[g.Title]) {
			t.Errorf("group %d = %q %v", i, g.Title, labels)
		}
	}
	for _, g := range navigation {
		for _, item := range g.Items {
			body := e.get(t, c, item.Path)
			var active, all []string
			for _, m := range sideLink.FindAllStringSubmatch(body, -1) {
				all = append(all, m[3])
				if m[2] != "" {
					active = append(active, m[3])
				}
			}
			if len(all) != 19 || !slices.Equal(active, []string{item.Label}) {
				t.Errorf("%s: %d menu entries, active %v", item.Path, len(all), active)
			}
			for _, title := range order {
				mustContain(t, body, `<p class="side-title">`+title+`</p>`)
			}
			mustContain(t, body, "<title>"+item.Label+" · ", `action="/admin/logout"`)
			if foreignScript(body) || len(ownScript.FindAllString(body, -1)) != 1 {
				t.Errorf("%s: want exactly the dashboard's own script", item.Path)
			}
		}
	}
	if body := e.do(http.MethodGet, "/admin/login", nil).Body.String(); strings.Contains(body, "<script") || strings.Contains(body, `class="side"`) {
		t.Error("the login page needs no script and has no menu")
	}
}

func TestStaticFiles_HeadersAndTheUnchangedPolicy(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	for path, contentType := range map[string]string{
		"/admin/static/admin.js": "text/javascript; charset=utf-8", "/admin/static/style.css": "text/css; charset=utf-8",
	} {
		rec := e.do(http.MethodGet, path+"?v=abc1234", nil)
		h := rec.Header()
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 || h.Get("Content-Type") != contentType ||
			h.Get("Cache-Control") != "public, max-age=31536000, immutable" || h.Get("Content-Security-Policy") != wantCSP ||
			h.Get("X-Content-Type-Options") != "nosniff" || h.Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s: %d %v", path, rec.Code, h)
		}
	}
	// Pages that show no images keep the plain policy.
	for _, path := range []string{"/admin", "/admin/features", "/admin/credit", "/admin/logs", "/admin/app"} {
		if got := e.do(http.MethodGet, path, nil, cookie(c)).Header().Get("Content-Security-Policy"); got != wantCSP {
			t.Errorf("%s: %q", path, got)
		}
	}
}

// seedDialogs puts one item on every list that opens items in a dialog.
func (e *env) seedDialogs(t *testing.T, c *http.Cookie) {
	t.Helper()
	e.addAsh(t)
	e.addCatalog(t)
	e.buyPlan(t)
	e.sale(t, saleA, payment.TransactionSucceeded)
	e.dash.cfg.Log.Info("hello", "requestId", "req-1")
	token := e.csrf(t, c)

	bulk := url.Values{"csrf": {token}, "count": {"2"}}
	bulk.Set("nonce", e.nonce(t, c, "/admin/quizzes/bulk", bulk))
	e.send(t, c, "/admin/quizzes/bulk/apply", bulk, http.StatusSeeOther)

	reward := url.Values{"csrf": {token}, "card": {"base1-4"}, "name": {"Charizard"}, "rarity": {"rare"}, "price": {"300"}, "stock": {"3"}}
	reward.Set("nonce", e.nonce(t, c, "/admin/rewards", reward))
	e.send(t, c, "/admin/rewards/apply", reward, http.StatusSeeOther)

	segment := segForm(c, "review")
	segment.Set("nonce", e.nonce(t, c, "/admin/segments", segment))
	body, _ := e.send(t, c, "/admin/segments", segment, http.StatusOK)
	e.send(t, c, "/admin/segments/apply", formOf(t, body, "/admin/segments/apply"), http.StatusSeeOther)

	body, _ = e.send(t, c, "/admin/campaigns", campaignFields(c), http.StatusOK)
	e.send(t, c, "/admin/campaigns/apply", formOf(t, body, "/admin/campaigns/apply"), http.StatusSeeOther)
}

func TestDialogs_EveryTargetHasTheMarkedPartAndAPolicyThatAllowsItsImages(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	e.seedDialogs(t, c)
	lists := []string{"/admin/features", "/admin/quizzes", "/admin/rewards", "/admin/rewards?q=char", "/admin/cards", "/admin/transactions",
		"/admin/subscriptions", "/admin/logs", "/admin/segments", "/admin/campaigns"}
	images := regexp.MustCompile(`<img[^>]* src="(https?://[^/"]+)`)
	for _, list := range lists {
		page := e.do(http.MethodGet, list, nil, cookie(c))
		policy := page.Header().Get("Content-Security-Policy")
		links := dialogLink.FindAllStringSubmatch(page.Body.String(), -1)
		if len(links) == 0 {
			t.Errorf("%s opens nothing in a dialog", list)
		}
		for _, m := range links {
			target := html.UnescapeString(m[1])
			body := e.get(t, c, target)
			if !strings.Contains(body, "data-dialog-content") {
				t.Errorf("%s -> %s has no marked part", list, target)
			}
			// The policy of the page under the dialog is the one that counts.
			for _, img := range images.FindAllStringSubmatch(body, -1) {
				if !strings.Contains(policy, img[1]) && !strings.HasPrefix(baseURL, img[1]) {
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
	e := newEnv(t)
	c := e.login(t)
	e.seedDialogs(t, c)
	token := e.csrf(t, c)
	quizID := strconv.FormatInt(e.quizList(t)[0].ID, 10)
	for name, step := range map[string]struct {
		path   string
		form   []string
		status int
	}{
		"flag review":      {"/admin/features", []string{"key", "quiz", "enabled", "on", "android", "on", "min_android", "0.0.0", "min_ios", "0.0.0", "percent", "50"}, 200},
		"flag refused":     {"/admin/features", []string{"key", "quiz", "min_android", "0.0.0", "min_ios", "0.0.0", "percent", "500"}, 400},
		"listed user":      {"/admin/features/users", []string{"key", "quiz", "email", "ash.ketchum@example.com"}, 200},
		"unknown email":    {"/admin/features/users", []string{"key", "quiz", "email", "nobody@example.com"}, 404},
		"credit review":    {"/admin/credit", []string{"user_id", flagUser, "operation", "add", "amount", "5", "note", "gift"}, 200},
		"credit refused":   {"/admin/credit", []string{"user_id", flagUser, "operation", "add", "amount", "0", "note", "gift"}, 400},
		"app review":       {"/admin/app", []string{"platform", "android", "min", "1.0.0", "latest", "", "url", ""}, 200},
		"app refused":      {"/admin/app", []string{"platform", "android", "min", "x", "latest", "", "url", ""}, 400},
		"card review":      {"/admin/cards", []string{"id", "1", "operation", "topup", "amount", "1000"}, 200},
		"card refused":     {"/admin/cards", []string{"id", "1", "operation", "topup", "amount", "0"}, 400},
		"reward stock":     {"/admin/rewards/stock", []string{"id", "1", "operation", "add", "amount", "2"}, 200},
		"reward too low":   {"/admin/rewards/stock", []string{"id", "1", "operation", "remove", "amount", "9"}, 400},
		"reward switch":    {"/admin/rewards/switch", []string{"id", "1", "to", "on"}, 200},
		"reward edit":      {"/admin/rewards/edit", []string{"id", "1", "name", "Zard", "rarity", "rare", "price", "300"}, 200},
		"quiz switch":      {"/admin/quizzes/switch", []string{"id", quizID, "to", "on"}, 200},
		"test account":     {"/admin/subscriptions", []string{"user", flagUser, "value", "on"}, 200},
		"refund review":    {"/admin/transactions", []string{"id", saleA}, 200},
		"segment deletion": {"/admin/segments/delete", []string{"id", "1"}, 200},
	} {
		form := url.Values{"csrf": {token}}
		for i := 0; i < len(step.form); i += 2 {
			form.Set(step.form[i], step.form[i+1])
		}
		code, body, _ := e.post(c, step.path, form)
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
	e := newEnv(t)
	c := e.login(t)
	e.seedDialogs(t, c)
	marked := regexp.MustCompile(`<(a|form)\b[^>]*\sdata-dialog[\s>][^>]*`)
	for _, path := range []string{"/admin/features", "/admin/features?key=quiz", "/admin/app", "/admin/quizzes", "/admin/rewards", "/admin/rewards?id=1",
		"/admin/cards?id=1", "/admin/transactions?id=" + saleA, "/admin/subscriptions?user=" + flagUser, "/admin/credit?user=" + flagUser, "/admin/segments"} {
		body := e.get(t, c, path)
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
	if body := e.get(t, c, "/admin"); !strings.Contains(body, `http-equiv="refresh"`) || marked.MatchString(body) {
		t.Error("the overview reloads itself, so it must not open dialogs")
	}
}

func TestMoneyTabs_CarryTheUserIDAndNoEmail(t *testing.T) {
	e := newEnv(t)
	e.addAsh(t)
	c := e.login(t)
	tabs := regexp.MustCompile(`(?s)<nav class="tabs".*?</nav>`)
	for path, active := range map[string]string{"/admin/credit": "Credit", "/admin/transactions": "Transactions", "/admin/subscriptions": "Subscriptions"} {
		if tabs.MatchString(e.get(t, c, path)) {
			t.Errorf("%s: tabs without a selected account", path)
		}
		nav := tabs.FindString(e.get(t, c, path+"?user="+flagUser))
		mustContain(t, nav, `href="/admin/credit?user=`+flagUser, `href="/admin/transactions?user=`+flagUser, `href="/admin/subscriptions?user=`+flagUser,
			`class="active" aria-current="page">`+active+`</a>`)
		if strings.Contains(nav, "@") || strings.Contains(nav, "email") {
			t.Errorf("%s: %s", path, nav)
		}
	}
}
