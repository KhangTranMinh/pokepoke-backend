package admin

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// campaignFields is a new behaviour campaign as the form posts it.
func campaignFields(c *http.Cookie) url.Values {
	return url.Values{"csrf": {csrfToken(c.Value)}, "id": {"0"}, "revision": {"0"}, "name": {"Cart reminder"}, "kind": {"behaviour"},
		"segment": {"0"}, "trigger": {"cart_added"}, "wait": {"30"}, "goal": {"reward_redeemed"}, "category": {"promotion"},
		"template": {"popup"}, "expiry": {"24"}, "channel_inapp": {"on"}, "link": {"rewards/cart"}, "image_url": {"https://example.com/card.png"},
		"vi_title": {"Quà vẫn chờ {ten}"}, "vi_body": {"Còn {ten_qua} trong giỏ"}, "vi_button": {"Xem giỏ"},
		"vi_fallback_ten": {"bạn"}, "vi_fallback_ten_qua": {"một thẻ"}}
}

// confirm posts step one and returns the hidden fields of step two.
func (e *env) confirm(t *testing.T, c *http.Cookie, path, action string, form url.Values) url.Values {
	t.Helper()
	body, _ := e.send(t, c, path, form, http.StatusOK)
	mustContain(t, body, `data-dialog-content`, "data-cancel")
	return formOf(t, body, action)
}

func TestCampaigns_NeedALoginAndTheCSRFToken(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	for _, p := range []string{"/admin/campaigns", "/admin/campaigns/new", "/admin/campaigns/edit?id=1", "/admin/campaigns/preview?id=1", "/admin/campaigns/test?id=1"} {
		if rec := e.do(http.MethodGet, p, nil); rec.Code != http.StatusSeeOther {
			t.Error(p, rec.Code)
		}
	}
	for _, p := range []string{"", "/apply", "/status", "/status/apply", "/stop", "/stop/apply", "/test", "/test/apply"} {
		p = "/admin/campaigns" + p
		if rec := e.do(http.MethodPost, p, url.Values{}); rec.Code != http.StatusSeeOther {
			t.Error(p, rec.Code)
		}
		if rec := e.do(http.MethodPost, p, url.Values{"csrf": {"nope"}, "id": {"0"}}, cookie(c)); rec.Code != http.StatusForbidden {
			t.Error(p, rec.Code)
		}
	}
}

func TestCampaigns_CreateEditStartPauseEnd(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	mustContain(t, e.get(t, c, "/admin/campaigns"), `aria-current="page">Campaigns</a>`, "No campaign yet.", "Emergency stop is off.",
		"Stop all", "inapp feature flag")
	body := e.get(t, c, "/admin/campaigns/new")
	mustContain(t, body, "New campaign", `data-dialog-content`, `value="cart_added"`, `name="vi_fallback_so_credit"`, `name="channel_push"`)
	if foreignScript(body) {
		t.Fatal("script")
	}

	// Validation keeps what was typed.
	bad := campaignFields(c)
	bad.Set("vi_fallback_ten", "")
	bad.Set("link", "https://evil.example")
	bad.Set("wait", "soon")
	bad.Del("channel_inapp")
	body, _ = e.send(t, c, "/admin/campaigns", bad, http.StatusBadRequest)
	mustContain(t, body, "required because the text uses {ten}", "choose a deeplink", "must be a whole number", "choose in-app, push or both", `value="Cart reminder"`)

	// Review writes nothing; confirm writes once.
	confirm := e.confirm(t, c, "/admin/campaigns", "/admin/campaigns/apply", campaignFields(c))
	mustContain(t, e.get(t, c, "/admin/campaigns"), "No campaign yet.")
	_, loc := e.send(t, c, "/admin/campaigns/apply", confirm, http.StatusSeeOther)
	if loc != "/admin/campaigns?done=saved" {
		t.Fatal(loc)
	}
	if _, loc = e.send(t, c, "/admin/campaigns/apply", confirm, http.StatusSeeOther); loc != "/admin/campaigns?done=duplicate" {
		t.Fatal(loc)
	}
	mustContain(t, e.get(t, c, "/admin/campaigns?done=saved"), "Saved.", "Cart reminder", "cart_added, wait 30 min, unless reward_redeemed", "everyone", ">draft<", ">Start</button>")
	again := campaignFields(c)
	nonce := e.confirm(t, c, "/admin/campaigns", "/admin/campaigns/apply", again)
	body, _ = e.send(t, c, "/admin/campaigns/apply", nonce, http.StatusConflict)
	mustContain(t, body, "another campaign already has this name")

	// Edit.
	mustContain(t, e.get(t, c, "/admin/campaigns/edit?id=1"), "Edit campaign", `value="30"`, `value="bạn"`, `value="rewards/cart"`)
	form := campaignFields(c)
	form.Set("id", "1")
	form.Set("revision", "1")
	body, _ = e.send(t, c, "/admin/campaigns", form, http.StatusOK)
	mustContain(t, body, "Nothing to change")
	form.Set("vi_title", "Mới")
	form.Del("vi_fallback_ten")
	confirm = e.confirm(t, c, "/admin/campaigns", "/admin/campaigns/apply", form)
	e.send(t, c, "/admin/campaigns/apply", confirm, http.StatusSeeOther)

	// Start, pause, resume, end.
	revision := "2"
	for _, step := range []struct{ do, done, pill string }{{"start", "started", "running"}, {"pause", "paused", "paused"}} {
		status := url.Values{"csrf": {csrfToken(c.Value)}, "id": {"1"}, "do": {step.do}}
		confirm = e.confirm(t, c, "/admin/campaigns/status", "/admin/campaigns/status/apply", status)
		if confirm.Get("revision") != revision {
			t.Fatal(confirm)
		}
		if _, loc = e.send(t, c, "/admin/campaigns/status/apply", confirm, http.StatusSeeOther); loc != "/admin/campaigns?done="+step.done {
			t.Fatal(loc)
		}
		mustContain(t, e.get(t, c, "/admin/campaigns"), ">"+step.pill+"<")
		revision = string(revision[0] + 1)
	}
	mustContain(t, e.get(t, c, "/admin/campaigns"), ">Resume</button>")
	mustContain(t, e.get(t, c, "/admin/campaigns/edit?id=1"), "This campaign has started")
	// A paused campaign keeps its timing.
	form.Set("revision", revision)
	form.Set("wait", "5")
	confirm = e.confirm(t, c, "/admin/campaigns", "/admin/campaigns/apply", form)
	body, _ = e.send(t, c, "/admin/campaigns/apply", confirm, http.StatusConflict)
	mustContain(t, body, "can not change after the campaign has started")
	// A stale confirmation is refused.
	end := url.Values{"csrf": {csrfToken(c.Value)}, "id": {"1"}, "do": {"end"}}
	confirm = e.confirm(t, c, "/admin/campaigns/status", "/admin/campaigns/status/apply", end)
	stale := url.Values{}
	for k, v := range confirm {
		stale[k] = v
	}
	stale.Set("revision", "1")
	stale.Set("nonce", strings.Repeat("a", 32))
	body, _ = e.send(t, c, "/admin/campaigns/status/apply", stale, http.StatusConflict)
	mustContain(t, body, "changed after you opened it")
	e.send(t, c, "/admin/campaigns/status/apply", confirm, http.StatusSeeOther)
	body = e.get(t, c, "/admin/campaigns")
	mustContain(t, body, ">ended<")
	if strings.Contains(body, ">Resume</button>") || strings.Contains(body, ">End</button>") {
		t.Fatal("buttons of an ended campaign")
	}
	if rec := e.do(http.MethodGet, "/admin/campaigns/edit?id=1", nil, cookie(c)); rec.Code != http.StatusConflict {
		t.Fatal(rec.Code)
	}
}

func TestCampaigns_StopPreviewTestAndUsedSegment(t *testing.T) {
	e := newEnv(t)
	e.seedJourney(t)
	c := e.login(t)
	seg := segForm(c, "review")
	seg.Set("nonce", strings.Repeat("c", 32))
	body, _ := e.send(t, c, "/admin/segments", seg, http.StatusOK)
	e.send(t, c, "/admin/segments/apply", formOf(t, body, "/admin/segments/apply"), http.StatusSeeOther)
	form := campaignFields(c)
	form.Set("segment", "1")
	e.send(t, c, "/admin/campaigns/apply", e.confirm(t, c, "/admin/campaigns", "/admin/campaigns/apply", form), http.StatusSeeOther)

	body, _ = e.send(t, c, "/admin/segments/delete", url.Values{"csrf": {csrfToken(c.Value)}, "id": {"1"}}, http.StatusConflict)
	mustContain(t, body, "used by campaign “Cart reminder”")

	body = e.get(t, c, "/admin/campaigns/preview?id=1")
	mustContain(t, body, "Quà vẫn chờ An", "Còn Pikachu trong giỏ", "Xem giỏ", `href="https://example.com/card.png"`)
	if strings.Contains(body, "<img") {
		t.Fatal("foreign image loaded")
	}
	// Test accounts.
	mustContain(t, e.get(t, c, "/admin/campaigns/test?id=1"), "No test account yet.")
	if _, err := e.db.Write.ExecContext(t.Context(), "INSERT INTO test_accounts (user_id, marked_by, created_at) VALUES (?, 'admin', 0)", journeyUser); err != nil {
		t.Fatal(err)
	}
	body = e.get(t, c, "/admin/campaigns/test?id=1")
	mustContain(t, body, "w***@example.com", `value="`+journeyUser+`"`)
	mustContain(t, e.get(t, c, "/admin/campaigns/preview?id=1&account="+journeyUser), "Quà vẫn chờ Walker", "Còn một thẻ trong giỏ", "{ten_qua}")
	send := url.Values{"csrf": {csrfToken(c.Value)}, "id": {"1"}, "account": {"someone"}, "channel": {"inapp"}}
	body, _ = e.send(t, c, "/admin/campaigns/test", send, http.StatusBadRequest)
	mustContain(t, body, "choose a test account")
	send.Set("account", journeyUser)
	confirm := e.confirm(t, c, "/admin/campaigns/test", "/admin/campaigns/test/apply", send)
	if _, loc := e.send(t, c, "/admin/campaigns/test/apply", confirm, http.StatusSeeOther); loc != "/admin/campaigns?done=tested" {
		t.Fatal(loc)
	}
	if !e.campaigns.Pending(journeyUser) {
		t.Fatal("no test message")
	}

	// Emergency stop and release.
	for _, step := range []struct{ to, done, want string }{{"on", "stopped", "Everything is stopped"}, {"off", "released", "Emergency stop is off."}} {
		confirm = e.confirm(t, c, "/admin/campaigns/stop", "/admin/campaigns/stop/apply", url.Values{"csrf": {csrfToken(c.Value)}, "to": {step.to}})
		if _, loc := e.send(t, c, "/admin/campaigns/stop/apply", confirm, http.StatusSeeOther); loc != "/admin/campaigns?done="+step.done {
			t.Fatal(loc)
		}
		mustContain(t, e.get(t, c, "/admin/campaigns"), step.want)
		if e.campaigns.Pending(journeyUser) {
			t.Fatal("still pending")
		}
	}
}

func TestCampaigns_PushChannel(t *testing.T) {
	e := newEnv(t)
	e.seedJourney(t)
	c := e.login(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := e.db.Write.ExecContext(t.Context(), q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO test_accounts (user_id, marked_by, created_at) VALUES (?, 'admin', 0)", journeyUser)
	form := campaignFields(c)
	form.Set("channel_push", "on")
	form.Del("channel_inapp")
	form.Del("vi_button") // a push has no button
	e.send(t, c, "/admin/campaigns/apply", e.confirm(t, c, "/admin/campaigns", "/admin/campaigns/apply", form), http.StatusSeeOther)
	mustContain(t, e.get(t, c, "/admin/campaigns"), "Registered for push: 0 devices of 0 accounts.", "0 · 0 · 0")
	body := e.get(t, c, "/admin/campaigns/preview?id=1")
	mustContain(t, body, "Poke Poke · now", "Quà vẫn chờ An")
	if strings.Contains(body, "inapp-button") {
		t.Fatal("in-app preview of a push campaign")
	}
	mustContain(t, e.get(t, c, "/admin/campaigns/edit?id=1"), `name="channel_push" value="on" checked`)

	send := url.Values{"csrf": {csrfToken(c.Value)}, "id": {"1"}, "account": {journeyUser}, "channel": {"inapp"}}
	body, _ = e.send(t, c, "/admin/campaigns/test", send, http.StatusBadRequest)
	mustContain(t, body, "choose a channel of the campaign")
	send.Set("channel", "push")
	confirm := e.confirm(t, c, "/admin/campaigns/test", "/admin/campaigns/test/apply", send)
	body, _ = e.send(t, c, "/admin/campaigns/test/apply", confirm, http.StatusConflict)
	mustContain(t, body, "no registered device")

	exec("INSERT INTO sessions (id, user_id, token_hash, created_at, last_used_at, expires_at) VALUES ('s1', ?, x'01', 0, 0, 9999999999999)", journeyUser)
	exec("INSERT INTO device_tokens (installation_id, user_id, session_id, token, created_at, updated_at) VALUES ('inst-1', ?, 's1', 'very-secret-token', 0, 0)", journeyUser)
	confirm = e.confirm(t, c, "/admin/campaigns/test", "/admin/campaigns/test/apply", send)
	if _, loc := e.send(t, c, "/admin/campaigns/test/apply", confirm, http.StatusSeeOther); loc != "/admin/campaigns?done=tested" {
		t.Fatal(loc)
	}
	body = e.get(t, c, "/admin/campaigns")
	mustContain(t, body, "Registered for push: 1 devices of 1 accounts.")
	if strings.Contains(body, "very-secret-token") {
		t.Fatal("a token is shown")
	}
}
