package segments_test

import (
	"context"
	"database/sql"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/seed"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/segment"
)

func TestSegments_NeedALoginAndTheCSRFToken(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	for _, p := range []string{"/admin/crm/segments", "/admin/crm/segments/new", "/admin/crm/segments/edit?id=1"} {
		if rec := e.Do(http.MethodGet, p, nil); rec.Code != http.StatusSeeOther {
			t.Error(p, rec.Code)
		}
	}
	for _, p := range []string{"/admin/crm/segments", "/admin/crm/segments/apply", "/admin/crm/segments/delete", "/admin/crm/segments/delete/apply"} {
		if rec := e.Do(http.MethodPost, p, url.Values{}); rec.Code != http.StatusSeeOther {
			t.Error(p, rec.Code)
		}
		if rec := e.Do(http.MethodPost, p, url.Values{"id": {"0"}}, server.Cookie(c)); rec.Code != http.StatusForbidden {
			t.Error(p, rec.Code)
		}
	}
}

func TestSegments_CountSaveEditDuplicateDelete(t *testing.T) {
	e := server.NewEnv(t)
	seed.Journey(t, e) // walker: android with push on, added a card to the cart
	for _, q := range []string{
		"INSERT INTO sessions (id, user_id, token_hash, created_at, last_used_at, expires_at) VALUES ('s1', '" + seed.JourneyUser + "', x'01', 0, 0, 9999999999999)",
		"INSERT INTO device_tokens (installation_id, user_id, session_id, token, created_at, updated_at) VALUES ('inst-1', '" + seed.JourneyUser + "', 's1', 'tok', 0, 0)",
	} {
		if _, err := e.DB.Write.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	c := e.Login(t)

	server.MustContain(t, e.Get(t, c, "/admin/crm/segments"), `aria-current="page">Segments</a>`, "No segment yet.")
	server.MustContain(t, e.Get(t, c, "/admin/crm/segments/new"), "New segment", `name="n.r.type" value="group"`, `value="add:r"`)

	// Count without saving.
	body, _ := e.Send(t, c, "/admin/crm/segments", server.SegForm(c, "count"), http.StatusOK)
	server.MustContain(t, body, "Who matches now", `<dt>Real accounts</dt><dd class="value">1</dd>`, `<dt>Can receive a push</dt><dd class="value">1</dd>`,
		"w***@example.com", "platform is Android AND (did cart_added at least 1× in 7 days OR credit at most 0)", `value="Cart people"`)
	if strings.Contains(body, "walker@") || server.ForeignScript(body) {
		t.Fatal("email in full or a script")
	}

	// Review writes nothing; confirm writes once.
	body, _ = e.Send(t, c, "/admin/crm/segments", server.SegForm(c, "review"), http.StatusOK)
	server.MustContain(t, body, "Create segment “Cart people”", "1 real accounts match now, 1 of them can receive a push")
	server.MustContain(t, e.Get(t, c, "/admin/crm/segments"), "No segment yet.")
	confirm := server.FormOf(t, body, "/admin/crm/segments/apply")
	_, loc := e.Send(t, c, "/admin/crm/segments/apply", confirm, http.StatusSeeOther)
	if loc != "/admin/crm/segments/edit?id=1&done=saved" {
		t.Fatal(loc)
	}
	if _, loc = e.Send(t, c, "/admin/crm/segments/apply", confirm, http.StatusSeeOther); loc != "/admin/crm/segments/edit?id=1&done=duplicate" {
		t.Fatal(loc)
	}
	server.MustContain(t, e.Get(t, c, "/admin/crm/segments"), "Cart people", "by admin", "created “Cart people”")
	body = e.Get(t, c, "/admin/crm/segments/edit?id=1&done=saved")
	server.MustContain(t, body, "Saved.", "Edit segment", `name="n.r.1.1.number" inputmode="numeric" maxlength="12" value="0"`, `<dt>Real accounts</dt><dd class="value">1</dd>`)

	// "Back to editing" keeps the conditions.
	form := server.SegForm(c, "review")
	form.Set("name", "Another")
	body, _ = e.Send(t, c, "/admin/crm/segments", form, http.StatusOK)
	back, _ := e.Send(t, c, "/admin/crm/segments", server.FormOf(t, body, "/admin/crm/segments"), http.StatusOK)
	server.MustContain(t, back, `value="Another"`, `value="add:r.1"`, `<option value="cart_added" selected>`)

	// Same name again is refused, the form kept.
	body, _ = e.Send(t, c, "/admin/crm/segments", server.SegForm(c, "review"), http.StatusOK)
	body, _ = e.Send(t, c, "/admin/crm/segments/apply", server.FormOf(t, body, "/admin/crm/segments/apply"), http.StatusConflict)
	server.MustContain(t, body, "another segment already has this name", `value="Cart people"`)

	// Edit: nothing to change, then a real change.
	form = server.SegForm(c, "review")
	form.Set("id", "1")
	form.Set("revision", "1")
	body, _ = e.Send(t, c, "/admin/crm/segments", form, http.StatusOK)
	server.MustContain(t, body, "Nothing to change")
	form.Set("name", "Cart")
	form.Set("n.r.0.value", "ios")
	body, _ = e.Send(t, c, "/admin/crm/segments", form, http.StatusOK)
	server.MustContain(t, body, "Save changes to “Cart people”", "platform is iOS", "0 real accounts match now")
	confirm = server.FormOf(t, body, "/admin/crm/segments/apply")
	e.Send(t, c, "/admin/crm/segments/apply", confirm, http.StatusSeeOther)
	// A form made from the old version is refused.
	confirm.Set("nonce", strings.Repeat("b", 32))
	confirm.Set("name", "Old tab")
	body, _ = e.Send(t, c, "/admin/crm/segments/apply", confirm, http.StatusConflict)
	server.MustContain(t, body, "changed after you opened it")
	server.MustContain(t, e.Get(t, c, "/admin/crm/segments/edit?id=1"), "changed “Cart” (was “Cart people”)")

	// Duplicate copies the conditions and saves nothing.
	server.MustContain(t, e.Get(t, c, "/admin/crm/segments/new?from=1"), `value="Cart (copy)"`, `<option value="ios" selected>`, `name="id" value="0"`)

	del := url.Values{"csrf": {auth.CSRFToken(c.Value)}, "id": {"1"}}
	body, _ = e.Send(t, c, "/admin/crm/segments/delete", del, http.StatusOK)
	server.MustContain(t, body, "Delete segment “Cart”")
	_, loc = e.Send(t, c, "/admin/crm/segments/delete/apply", server.FormOf(t, body, "/admin/crm/segments/delete/apply"), http.StatusSeeOther)
	if loc != "/admin/crm/segments?done=deleted" {
		t.Fatal(loc)
	}
	server.MustContain(t, e.Get(t, c, loc), "Deleted.", "No segment yet.", "deleted “Cart”")
	if rec := e.Do(http.MethodGet, "/admin/crm/segments/edit?id=1", nil, server.Cookie(c)); rec.Code != http.StatusNotFound {
		t.Fatal(rec.Code)
	}
}

func TestSegments_ButtonsChangeTheFormAndKeepWhatWasTyped(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	form := server.SegForm(c, "add:r.1")
	form.Set("n.r.1.new", "app_version")
	form.Set("name", `a"<b>`)
	body, _ := e.Send(t, c, "/admin/crm/segments", form, http.StatusOK)
	server.MustContain(t, body, `name="n.r.1.2.type" value="app_version"`, `value="a&#34;&lt;b&gt;"`)

	body, _ = e.Send(t, c, "/admin/crm/segments", server.SegForm(c, "group:r.1"), http.StatusOK)
	server.MustContain(t, body, `name="n.r.1.2.type" value="group"`)
	if strings.Contains(body, `value="group:r.1.2"`) {
		t.Fatal("a fourth level is offered")
	}
	body, _ = e.Send(t, c, "/admin/crm/segments", server.SegForm(c, "remove:r.0"), http.StatusOK)
	server.MustContain(t, body, `name="n.r.0.type" value="group"`)
	if strings.Contains(body, `value="platform"`+`>`+"\n  <div") || strings.Contains(body, "n.r.1.type") {
		t.Fatal("not removed")
	}
	body, _ = e.Send(t, c, "/admin/crm/segments", server.SegForm(c, "add:r.9"), http.StatusOK)
	server.MustContain(t, body, "no longer matches the form")

	// A rejected form says where and keeps the text.
	form = server.SegForm(c, "review")
	form.Set("name", " ")
	form.Set("n.r.1.0.times", "many")
	form.Set("n.r.1.0.days", "120")
	form.Set("n.r.1.1.number", "1; DROP TABLE users")
	body, _ = e.Send(t, c, "/admin/crm/segments", form, http.StatusBadRequest)
	server.MustContain(t, body, "give the segment a name", "times must be a whole number", "events are kept 90 days", "the balance must be a whole number",
		`value="many"`, `value="120"`, `value="1; DROP TABLE users"`)
	// An empty group.
	form = url.Values{"csrf": {auth.CSRFToken(c.Value)}, "id": {"0"}, "revision": {"0"}, "name": {"x"}, "do": {"count"}, "n.r.type": {"group"}, "n.r.match": {"all"}}
	body, _ = e.Send(t, c, "/admin/crm/segments", form, http.StatusBadRequest)
	server.MustContain(t, body, "an empty group is not allowed")

	// Forms this page never made.
	for name, value := range map[string]string{"n.r.type": "platform", "n.r.0.type": "sql", "id": "x", "n.r.1.1.0.0.0.type": "group"} {
		form := server.SegForm(c, "count")
		form.Set(name, value)
		if name == "n.r.1.1.0.0.0.type" {
			form.Set("n.r.1.1.type", "group")
			form.Set("n.r.1.1.0.type", "group")
			form.Set("n.r.1.1.0.0.type", "group")
		}
		e.Send(t, c, "/admin/crm/segments", form, http.StatusBadRequest)
	}
	bad := url.Values{"csrf": {auth.CSRFToken(c.Value)}, "id": {"0"}, "revision": {"0"}, "name": {"x"}, "nonce": {strings.Repeat("a", 32)},
		"definition": {`{"version":1,"root":{"match":"all","items":[]}}`}}
	e.Send(t, c, "/admin/crm/segments/apply", bad, http.StatusBadRequest)
}

func TestSegments_AUsedSegmentIsNotDeletedAndAnUnreadableOneOnlyDeleted(t *testing.T) {
	e := server.NewEnv(t, func(cfg *admin.Config) {
		cfg.Segments = segment.NewService(cfg.Source.(segment.Store), cfg.Clock, segment.WithUsage(
			func(context.Context, *sql.Tx, int64) ([]string, error) { return []string{"campaign Win back"}, nil }))
	})
	c := e.Login(t)
	if _, err := e.DB.Write.ExecContext(t.Context(), `INSERT INTO segments (name, definition, created_at, created_by, updated_at, updated_by)
		VALUES ('future', '{"version":9}', 1, 'a', 1, 'a')`); err != nil {
		t.Fatal(err)
	}
	server.MustContain(t, e.Get(t, c, "/admin/crm/segments"), "future", "(can not be read)")
	server.MustContain(t, e.Get(t, c, "/admin/crm/segments/edit?id=1"), "can not be read by this version", "Review deletion")
	server.MustContain(t, e.Get(t, c, "/admin/crm/segments/new?from=1"), "nothing to copy")
	form := url.Values{"csrf": {auth.CSRFToken(c.Value)}, "id": {"1"}, "revision": {"1"}, "nonce": {strings.Repeat("c", 32)}}
	e.Send(t, c, "/admin/crm/segments/delete", form, http.StatusConflict)
	body, _ := e.Send(t, c, "/admin/crm/segments/delete/apply", form, http.StatusConflict)
	server.MustContain(t, body, "can not be read")
}

func TestSegments_FromAFunnel(t *testing.T) {
	e := server.NewEnv(t)
	seed.Journey(t, e)
	c := e.Login(t)
	body := e.Get(t, c, "/admin/crm/journeys?view=funnel")
	server.MustContain(t, body, "1. screen rewards")
	// seedJourney stops before reward_redeemed: one person left at step 4.
	link := "/admin/crm/segments/new?days=7&did=screen%3Arewards&did=cart_added&did=screen%3Acart&not=reward_redeemed"
	server.MustContain(t, body, strings.ReplaceAll(link, "&", "&amp;"))
	body = e.Get(t, c, link)
	server.MustContain(t, body, `value="Dropped before reward_redeemed"`, "Made from a funnel", `<dt>Real accounts</dt><dd class="value">1</dd>`,
		"did not do reward_redeemed in 7 days")
	// Nonsense in the URL gives an empty form.
	body = e.Get(t, c, "/admin/crm/segments/new?not=nonsense&did=x&days=9000")
	if strings.Contains(body, "Made from a funnel") {
		t.Fatal("prefilled")
	}
	if rec := e.Do(http.MethodGet, "/admin/crm/segments/new?from="+strconv.Itoa(99), nil, server.Cookie(c)); rec.Code != http.StatusNotFound {
		t.Fatal(rec.Code)
	}
}

// The largest definition still fits the size limit of a posted form.
func TestSegments_TheLargestOneCanBeSaved(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	form := url.Values{"csrf": {auth.CSRFToken(c.Value)}, "id": {"0"}, "revision": {"0"}, "name": {strings.Repeat("é", segment.MaxName)},
		"do": {"review"}, "n.r.type": {"group"}, "n.r.match": {"any"}}
	for i := range segment.MaxConditions {
		p := "n.r." + strconv.Itoa(i) + "."
		form.Set(p+"type", "did")
		form.Set(p+"event", "payment_succeeded:subscription_purchase")
		form.Set(p+"times", "1000")
		form.Set(p+"days", "90")
	}
	body, _ := e.Send(t, c, "/admin/crm/segments", form, http.StatusOK)
	e.Send(t, c, "/admin/crm/segments/apply", server.FormOf(t, body, "/admin/crm/segments/apply"), http.StatusSeeOther)
}
