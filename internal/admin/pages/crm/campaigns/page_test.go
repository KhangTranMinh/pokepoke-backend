package campaigns_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/seed"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
)

func TestCampaignReport_Dialog(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	for _, f := range []struct{ name, category, goal string }{{"Promo", "promotion", "reward_redeemed"}, {"Bill", "service", ""}} {
		form := server.CampaignFields(c)
		form.Set("name", f.name)
		form.Set("category", f.category)
		form.Set("goal", f.goal)
		e.Send(t, c, "/admin/crm/campaigns/apply", e.Confirm(t, c, "/admin/crm/campaigns", "/admin/crm/campaigns/apply", form), http.StatusSeeOther)
	}
	server.MustContain(t, e.Get(t, c, "/admin/crm/campaigns"), ">draft<")
	for _, id := range []string{"1", "2"} {
		status := url.Values{"csrf": {auth.CSRFToken(c.Value)}, "id": {id}, "do": {"start"}}
		e.Send(t, c, "/admin/crm/campaigns/status/apply", e.Confirm(t, c, "/admin/crm/campaigns/status", "/admin/crm/campaigns/status/apply", status), http.StatusSeeOther)
	}
	server.MustContain(t, e.Get(t, c, "/admin/crm/campaigns"), `href="/admin/crm/campaigns/report?id=1" data-dialog`)
	body := e.Get(t, c, "/admin/crm/campaigns/report?id=1")
	server.MustContain(t, body, "Report “Promo”", "data-dialog-content", "Eligible", "Control group", "fewer than 100", "No difference yet",
		"drawn before quiet hours", "reward_redeemed")
	server.MustContain(t, e.Get(t, c, "/admin/crm/campaigns/report?id=2"), "conversion can not be measured")
	for _, p := range []string{"/admin/crm/campaigns/report?id=9", "/admin/crm/campaigns/report?id=x"} {
		if rec := e.Do(http.MethodGet, p, nil, server.Cookie(c)); rec.Code != http.StatusNotFound {
			t.Error(p, rec.Code)
		}
	}
	if rec := e.Do(http.MethodGet, "/admin/crm/campaigns/report?id=1", nil); rec.Code != http.StatusSeeOther {
		t.Fatal(rec.Code)
	}
}

func TestCampaigns_NeedALoginAndTheCSRFToken(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	for _, p := range []string{"/admin/crm/campaigns", "/admin/crm/campaigns/new", "/admin/crm/campaigns/edit?id=1", "/admin/crm/campaigns/preview?id=1", "/admin/crm/campaigns/test?id=1"} {
		if rec := e.Do(http.MethodGet, p, nil); rec.Code != http.StatusSeeOther {
			t.Error(p, rec.Code)
		}
	}
	for _, p := range []string{"", "/apply", "/status", "/status/apply", "/stop", "/stop/apply", "/test", "/test/apply"} {
		p = "/admin/crm/campaigns" + p
		if rec := e.Do(http.MethodPost, p, url.Values{}); rec.Code != http.StatusSeeOther {
			t.Error(p, rec.Code)
		}
		if rec := e.Do(http.MethodPost, p, url.Values{"csrf": {"nope"}, "id": {"0"}}, server.Cookie(c)); rec.Code != http.StatusForbidden {
			t.Error(p, rec.Code)
		}
	}
}

func TestCampaigns_CreateEditStartPauseEnd(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	server.MustContain(t, e.Get(t, c, "/admin/crm/campaigns"), `aria-current="page">Campaigns</a>`, "No campaign yet.", "Emergency stop is off.",
		"Stop all", "inapp feature flag")
	body := e.Get(t, c, "/admin/crm/campaigns/new")
	server.MustContain(t, body, "New campaign", `data-dialog-content`, `value="cart_added"`, `name="vi_fallback_so_credit"`, `name="channel_push"`)
	if server.ForeignScript(body) {
		t.Fatal("script")
	}

	// Validation keeps what was typed.
	bad := server.CampaignFields(c)
	bad.Set("vi_fallback_ten", "")
	bad.Set("link", "https://evil.example")
	bad.Set("wait", "soon")
	bad.Del("channel_inapp")
	body, _ = e.Send(t, c, "/admin/crm/campaigns", bad, http.StatusBadRequest)
	server.MustContain(t, body, "required because the text uses {ten}", "choose a deeplink", "must be a whole number", "choose in-app, push or both", `value="Cart reminder"`)

	// Review writes nothing; confirm writes once.
	confirm := e.Confirm(t, c, "/admin/crm/campaigns", "/admin/crm/campaigns/apply", server.CampaignFields(c))
	server.MustContain(t, e.Get(t, c, "/admin/crm/campaigns"), "No campaign yet.")
	_, loc := e.Send(t, c, "/admin/crm/campaigns/apply", confirm, http.StatusSeeOther)
	if loc != "/admin/crm/campaigns?done=saved" {
		t.Fatal(loc)
	}
	if _, loc = e.Send(t, c, "/admin/crm/campaigns/apply", confirm, http.StatusSeeOther); loc != "/admin/crm/campaigns?done=duplicate" {
		t.Fatal(loc)
	}
	server.MustContain(t, e.Get(t, c, "/admin/crm/campaigns?done=saved"), "Saved.", "Cart reminder", "cart_added, wait 30 min, unless reward_redeemed", "everyone", ">draft<", ">Start</button>")
	again := server.CampaignFields(c)
	nonce := e.Confirm(t, c, "/admin/crm/campaigns", "/admin/crm/campaigns/apply", again)
	body, _ = e.Send(t, c, "/admin/crm/campaigns/apply", nonce, http.StatusConflict)
	server.MustContain(t, body, "another campaign already has this name")

	// Edit.
	server.MustContain(t, e.Get(t, c, "/admin/crm/campaigns/edit?id=1"), "Edit campaign", `value="30"`, `value="bạn"`, `value="rewards/cart"`)
	form := server.CampaignFields(c)
	form.Set("id", "1")
	form.Set("revision", "1")
	body, _ = e.Send(t, c, "/admin/crm/campaigns", form, http.StatusOK)
	server.MustContain(t, body, "Nothing to change")
	form.Set("vi_title", "Mới")
	form.Del("vi_fallback_ten")
	confirm = e.Confirm(t, c, "/admin/crm/campaigns", "/admin/crm/campaigns/apply", form)
	e.Send(t, c, "/admin/crm/campaigns/apply", confirm, http.StatusSeeOther)

	// Start, pause, resume, end.
	revision := "2"
	for _, step := range []struct{ do, done, pill string }{{"start", "started", "running"}, {"pause", "paused", "paused"}} {
		status := url.Values{"csrf": {auth.CSRFToken(c.Value)}, "id": {"1"}, "do": {step.do}}
		confirm = e.Confirm(t, c, "/admin/crm/campaigns/status", "/admin/crm/campaigns/status/apply", status)
		if confirm.Get("revision") != revision {
			t.Fatal(confirm)
		}
		if _, loc = e.Send(t, c, "/admin/crm/campaigns/status/apply", confirm, http.StatusSeeOther); loc != "/admin/crm/campaigns?done="+step.done {
			t.Fatal(loc)
		}
		server.MustContain(t, e.Get(t, c, "/admin/crm/campaigns"), ">"+step.pill+"<")
		revision = string(revision[0] + 1)
	}
	server.MustContain(t, e.Get(t, c, "/admin/crm/campaigns"), ">Resume</button>")
	server.MustContain(t, e.Get(t, c, "/admin/crm/campaigns/edit?id=1"), "This campaign has started")
	// A paused campaign keeps its timing.
	form.Set("revision", revision)
	form.Set("wait", "5")
	confirm = e.Confirm(t, c, "/admin/crm/campaigns", "/admin/crm/campaigns/apply", form)
	body, _ = e.Send(t, c, "/admin/crm/campaigns/apply", confirm, http.StatusConflict)
	server.MustContain(t, body, "can not change after the campaign has started")
	// A stale confirmation is refused.
	end := url.Values{"csrf": {auth.CSRFToken(c.Value)}, "id": {"1"}, "do": {"end"}}
	confirm = e.Confirm(t, c, "/admin/crm/campaigns/status", "/admin/crm/campaigns/status/apply", end)
	stale := url.Values{}
	for k, v := range confirm {
		stale[k] = v
	}
	stale.Set("revision", "1")
	stale.Set("nonce", strings.Repeat("a", 32))
	body, _ = e.Send(t, c, "/admin/crm/campaigns/status/apply", stale, http.StatusConflict)
	server.MustContain(t, body, "changed after you opened it")
	e.Send(t, c, "/admin/crm/campaigns/status/apply", confirm, http.StatusSeeOther)
	body = e.Get(t, c, "/admin/crm/campaigns")
	server.MustContain(t, body, ">ended<")
	if strings.Contains(body, ">Resume</button>") || strings.Contains(body, ">End</button>") {
		t.Fatal("buttons of an ended campaign")
	}
	if rec := e.Do(http.MethodGet, "/admin/crm/campaigns/edit?id=1", nil, server.Cookie(c)); rec.Code != http.StatusConflict {
		t.Fatal(rec.Code)
	}
}

func TestCampaigns_StopPreviewTestAndUsedSegment(t *testing.T) {
	e := server.NewEnv(t)
	seed.Journey(t, e)
	c := e.Login(t)
	seg := server.SegForm(c, "review")
	seg.Set("nonce", strings.Repeat("c", 32))
	body, _ := e.Send(t, c, "/admin/crm/segments", seg, http.StatusOK)
	e.Send(t, c, "/admin/crm/segments/apply", server.FormOf(t, body, "/admin/crm/segments/apply"), http.StatusSeeOther)
	form := server.CampaignFields(c)
	form.Set("segment", "1")
	e.Send(t, c, "/admin/crm/campaigns/apply", e.Confirm(t, c, "/admin/crm/campaigns", "/admin/crm/campaigns/apply", form), http.StatusSeeOther)

	body, _ = e.Send(t, c, "/admin/crm/segments/delete", url.Values{"csrf": {auth.CSRFToken(c.Value)}, "id": {"1"}}, http.StatusConflict)
	server.MustContain(t, body, "used by campaign “Cart reminder”")

	body = e.Get(t, c, "/admin/crm/campaigns/preview?id=1")
	server.MustContain(t, body, "Quà vẫn chờ An", "Còn Pikachu trong giỏ", "Xem giỏ", `href="https://example.com/card.png"`)
	if strings.Contains(body, "<img") {
		t.Fatal("foreign image loaded")
	}
	// Test accounts.
	server.MustContain(t, e.Get(t, c, "/admin/crm/campaigns/test?id=1"), "No test account yet.")
	if _, err := e.DB.Write.ExecContext(t.Context(), "INSERT INTO test_accounts (user_id, marked_by, created_at) VALUES (?, 'admin', 0)", seed.JourneyUser); err != nil {
		t.Fatal(err)
	}
	body = e.Get(t, c, "/admin/crm/campaigns/test?id=1")
	server.MustContain(t, body, "w***@example.com", `value="`+seed.JourneyUser+`"`)
	server.MustContain(t, e.Get(t, c, "/admin/crm/campaigns/preview?id=1&account="+seed.JourneyUser), "Quà vẫn chờ Walker", "Còn một thẻ trong giỏ", "{ten_qua}")
	send := url.Values{"csrf": {auth.CSRFToken(c.Value)}, "id": {"1"}, "account": {"someone"}, "channel": {"inapp"}}
	body, _ = e.Send(t, c, "/admin/crm/campaigns/test", send, http.StatusBadRequest)
	server.MustContain(t, body, "choose a test account")
	send.Set("account", seed.JourneyUser)
	confirm := e.Confirm(t, c, "/admin/crm/campaigns/test", "/admin/crm/campaigns/test/apply", send)
	if _, loc := e.Send(t, c, "/admin/crm/campaigns/test/apply", confirm, http.StatusSeeOther); loc != "/admin/crm/campaigns?done=tested" {
		t.Fatal(loc)
	}
	if !e.Campaigns.Pending(seed.JourneyUser) {
		t.Fatal("no test message")
	}

	// Emergency stop and release.
	for _, step := range []struct{ to, done, want string }{{"on", "stopped", "Everything is stopped"}, {"off", "released", "Emergency stop is off."}} {
		confirm = e.Confirm(t, c, "/admin/crm/campaigns/stop", "/admin/crm/campaigns/stop/apply", url.Values{"csrf": {auth.CSRFToken(c.Value)}, "to": {step.to}})
		if _, loc := e.Send(t, c, "/admin/crm/campaigns/stop/apply", confirm, http.StatusSeeOther); loc != "/admin/crm/campaigns?done="+step.done {
			t.Fatal(loc)
		}
		server.MustContain(t, e.Get(t, c, "/admin/crm/campaigns"), step.want)
		if e.Campaigns.Pending(seed.JourneyUser) {
			t.Fatal("still pending")
		}
	}
}

func TestCampaigns_PushChannel(t *testing.T) {
	e := server.NewEnv(t)
	seed.Journey(t, e)
	c := e.Login(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := e.DB.Write.ExecContext(t.Context(), q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO test_accounts (user_id, marked_by, created_at) VALUES (?, 'admin', 0)", seed.JourneyUser)
	form := server.CampaignFields(c)
	form.Set("channel_push", "on")
	form.Del("channel_inapp")
	form.Del("vi_button") // a push has no button
	e.Send(t, c, "/admin/crm/campaigns/apply", e.Confirm(t, c, "/admin/crm/campaigns", "/admin/crm/campaigns/apply", form), http.StatusSeeOther)
	server.MustContain(t, e.Get(t, c, "/admin/crm/campaigns"), "Registered for push: 0 devices of 0 accounts.", "0 · 0 · 0")
	body := e.Get(t, c, "/admin/crm/campaigns/preview?id=1")
	server.MustContain(t, body, "Poke Poke · now", "Quà vẫn chờ An")
	if strings.Contains(body, "inapp-button") {
		t.Fatal("in-app preview of a push campaign")
	}
	server.MustContain(t, e.Get(t, c, "/admin/crm/campaigns/edit?id=1"), `name="channel_push" value="on" checked`)

	send := url.Values{"csrf": {auth.CSRFToken(c.Value)}, "id": {"1"}, "account": {seed.JourneyUser}, "channel": {"inapp"}}
	body, _ = e.Send(t, c, "/admin/crm/campaigns/test", send, http.StatusBadRequest)
	server.MustContain(t, body, "choose a channel of the campaign")
	send.Set("channel", "push")
	confirm := e.Confirm(t, c, "/admin/crm/campaigns/test", "/admin/crm/campaigns/test/apply", send)
	body, _ = e.Send(t, c, "/admin/crm/campaigns/test/apply", confirm, http.StatusConflict)
	server.MustContain(t, body, "no registered device")

	exec("INSERT INTO sessions (id, user_id, token_hash, created_at, last_used_at, expires_at) VALUES ('s1', ?, x'01', 0, 0, 9999999999999)", seed.JourneyUser)
	exec("INSERT INTO device_tokens (installation_id, user_id, session_id, token, created_at, updated_at) VALUES ('inst-1', ?, 's1', 'very-secret-token', 0, 0)", seed.JourneyUser)
	confirm = e.Confirm(t, c, "/admin/crm/campaigns/test", "/admin/crm/campaigns/test/apply", send)
	if _, loc := e.Send(t, c, "/admin/crm/campaigns/test/apply", confirm, http.StatusSeeOther); loc != "/admin/crm/campaigns?done=tested" {
		t.Fatal(loc)
	}
	body = e.Get(t, c, "/admin/crm/campaigns")
	server.MustContain(t, body, "Registered for push: 1 device of 1 account.")
	if strings.Contains(body, "very-secret-token") {
		t.Fatal("a token is shown")
	}
}

func TestCampaigns_FormsThatNoPageSendsAreRefused(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	token := e.CSRF(t, c)
	for _, tt := range []struct {
		path   string
		form   url.Values
		status int
	}{
		{"/admin/crm/campaigns/status", url.Values{"do": {"explode"}, "id": {"1"}}, http.StatusBadRequest},
		{"/admin/crm/campaigns/status", url.Values{"do": {"pause"}, "id": {"99"}}, http.StatusNotFound},
		{"/admin/crm/campaigns/status/apply", url.Values{"do": {"pause"}}, http.StatusBadRequest},
		{"/admin/crm/campaigns/stop", url.Values{"to": {"maybe"}}, http.StatusBadRequest},
		{"/admin/crm/campaigns/stop/apply", url.Values{"to": {"maybe"}}, http.StatusBadRequest},
		{"/admin/crm/campaigns/stop/apply", url.Values{"to": {"on"}}, http.StatusBadRequest},
	} {
		tt.form.Set("csrf", token)
		if code, _, _ := e.Post(c, tt.path, tt.form); code != tt.status {
			t.Errorf("%s %v: %d, want %d", tt.path, tt.form, code, tt.status)
		}
	}
}
