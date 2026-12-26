package admin

import (
	"context"
	"database/sql"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/segment"
)

// segForm is a new segment: platform is android AND (did cart_added OR credit at most 0).
func segForm(c *http.Cookie, do string) url.Values {
	return url.Values{"csrf": {csrfToken(c.Value)}, "id": {"0"}, "revision": {"0"}, "name": {"Cart people"}, "do": {do},
		"n.r.type": {"group"}, "n.r.match": {"all"},
		"n.r.0.type": {"platform"}, "n.r.0.op": {"is"}, "n.r.0.value": {"android"},
		"n.r.1.type": {"group"}, "n.r.1.match": {"any"},
		"n.r.1.0.type": {"did"}, "n.r.1.0.event": {"cart_added"}, "n.r.1.0.times": {"1"}, "n.r.1.0.days": {"7"},
		"n.r.1.1.type": {"credit"}, "n.r.1.1.op": {"at_most"}, "n.r.1.1.number": {"0"},
	}
}

func (e *env) send(t *testing.T, c *http.Cookie, path string, form url.Values, want int) (body, location string) {
	t.Helper()
	rec := e.do(http.MethodPost, path, form, cookie(c))
	if rec.Code != want {
		t.Fatal(path, form.Get("do"), rec.Code, rec.Body.String())
	}
	return rec.Body.String(), rec.Header().Get("Location")
}

func TestSegments_NeedALoginAndTheCSRFToken(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	for _, p := range []string{"/admin/segments", "/admin/segments/new", "/admin/segments/edit?id=1"} {
		if rec := e.do(http.MethodGet, p, nil); rec.Code != http.StatusSeeOther {
			t.Error(p, rec.Code)
		}
	}
	for _, p := range []string{"/admin/segments", "/admin/segments/apply", "/admin/segments/delete", "/admin/segments/delete/apply"} {
		if rec := e.do(http.MethodPost, p, url.Values{}); rec.Code != http.StatusSeeOther {
			t.Error(p, rec.Code)
		}
		if rec := e.do(http.MethodPost, p, url.Values{"id": {"0"}}, cookie(c)); rec.Code != http.StatusForbidden {
			t.Error(p, rec.Code)
		}
	}
}

func TestSegments_CountSaveEditDuplicateDelete(t *testing.T) {
	e := newEnv(t)
	e.seedJourney(t) // walker: android with push on, added a card to the cart
	for _, q := range []string{
		"INSERT INTO sessions (id, user_id, token_hash, created_at, last_used_at, expires_at) VALUES ('s1', '" + journeyUser + "', x'01', 0, 0, 9999999999999)",
		"INSERT INTO device_tokens (installation_id, user_id, session_id, token, created_at, updated_at) VALUES ('inst-1', '" + journeyUser + "', 's1', 'tok', 0, 0)",
	} {
		if _, err := e.db.Write.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	c := e.login(t)

	mustContain(t, e.get(t, c, "/admin/segments"), `aria-current="page">Segments</a>`, "No segment yet.")
	mustContain(t, e.get(t, c, "/admin/segments/new"), "New segment", `name="n.r.type" value="group"`, `value="add:r"`)

	// Count without saving.
	body, _ := e.send(t, c, "/admin/segments", segForm(c, "count"), http.StatusOK)
	mustContain(t, body, "Who matches now", `<dt>Real accounts</dt><dd class="value">1</dd>`, `<dt>Can receive a push</dt><dd class="value">1</dd>`,
		"w***@example.com", "platform is Android AND (did cart_added at least 1× in 7 days OR credit at most 0)", `value="Cart people"`)
	if strings.Contains(body, "walker@") || foreignScript(body) {
		t.Fatal("email in full or a script")
	}

	// Review writes nothing; confirm writes once.
	body, _ = e.send(t, c, "/admin/segments", segForm(c, "review"), http.StatusOK)
	mustContain(t, body, "Create segment “Cart people”", "1 real accounts match now, 1 of them can receive a push")
	mustContain(t, e.get(t, c, "/admin/segments"), "No segment yet.")
	confirm := formOf(t, body, "/admin/segments/apply")
	_, loc := e.send(t, c, "/admin/segments/apply", confirm, http.StatusSeeOther)
	if loc != "/admin/segments/edit?id=1&done=saved" {
		t.Fatal(loc)
	}
	if _, loc = e.send(t, c, "/admin/segments/apply", confirm, http.StatusSeeOther); loc != "/admin/segments/edit?id=1&done=duplicate" {
		t.Fatal(loc)
	}
	mustContain(t, e.get(t, c, "/admin/segments"), "Cart people", "by admin", "created “Cart people”")
	body = e.get(t, c, "/admin/segments/edit?id=1&done=saved")
	mustContain(t, body, "Saved.", "Edit segment", `name="n.r.1.1.number" inputmode="numeric" maxlength="12" value="0"`, `<dt>Real accounts</dt><dd class="value">1</dd>`)

	// "Back to editing" keeps the conditions.
	form := segForm(c, "review")
	form.Set("name", "Another")
	body, _ = e.send(t, c, "/admin/segments", form, http.StatusOK)
	back, _ := e.send(t, c, "/admin/segments", formOf(t, body, "/admin/segments"), http.StatusOK)
	mustContain(t, back, `value="Another"`, `value="add:r.1"`, `<option value="cart_added" selected>`)

	// Same name again is refused, the form kept.
	body, _ = e.send(t, c, "/admin/segments", segForm(c, "review"), http.StatusOK)
	body, _ = e.send(t, c, "/admin/segments/apply", formOf(t, body, "/admin/segments/apply"), http.StatusConflict)
	mustContain(t, body, "another segment already has this name", `value="Cart people"`)

	// Edit: nothing to change, then a real change.
	form = segForm(c, "review")
	form.Set("id", "1")
	form.Set("revision", "1")
	body, _ = e.send(t, c, "/admin/segments", form, http.StatusOK)
	mustContain(t, body, "Nothing to change")
	form.Set("name", "Cart")
	form.Set("n.r.0.value", "ios")
	body, _ = e.send(t, c, "/admin/segments", form, http.StatusOK)
	mustContain(t, body, "Save changes to “Cart people”", "platform is iOS", "0 real accounts match now")
	confirm = formOf(t, body, "/admin/segments/apply")
	e.send(t, c, "/admin/segments/apply", confirm, http.StatusSeeOther)
	// A form made from the old version is refused.
	confirm.Set("nonce", strings.Repeat("b", 32))
	confirm.Set("name", "Old tab")
	body, _ = e.send(t, c, "/admin/segments/apply", confirm, http.StatusConflict)
	mustContain(t, body, "changed after you opened it")
	mustContain(t, e.get(t, c, "/admin/segments/edit?id=1"), "changed “Cart” (was “Cart people”)")

	// Duplicate copies the conditions and saves nothing.
	mustContain(t, e.get(t, c, "/admin/segments/new?from=1"), `value="Cart (copy)"`, `<option value="ios" selected>`, `name="id" value="0"`)

	del := url.Values{"csrf": {csrfToken(c.Value)}, "id": {"1"}}
	body, _ = e.send(t, c, "/admin/segments/delete", del, http.StatusOK)
	mustContain(t, body, "Delete segment “Cart”")
	_, loc = e.send(t, c, "/admin/segments/delete/apply", formOf(t, body, "/admin/segments/delete/apply"), http.StatusSeeOther)
	if loc != "/admin/segments?done=deleted" {
		t.Fatal(loc)
	}
	mustContain(t, e.get(t, c, loc), "Deleted.", "No segment yet.", "deleted “Cart”")
	if rec := e.do(http.MethodGet, "/admin/segments/edit?id=1", nil, cookie(c)); rec.Code != http.StatusNotFound {
		t.Fatal(rec.Code)
	}
}

func TestSegments_ButtonsChangeTheFormAndKeepWhatWasTyped(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	form := segForm(c, "add:r.1")
	form.Set("n.r.1.new", "app_version")
	form.Set("name", `a"<b>`)
	body, _ := e.send(t, c, "/admin/segments", form, http.StatusOK)
	mustContain(t, body, `name="n.r.1.2.type" value="app_version"`, `value="a&#34;&lt;b&gt;"`)

	body, _ = e.send(t, c, "/admin/segments", segForm(c, "group:r.1"), http.StatusOK)
	mustContain(t, body, `name="n.r.1.2.type" value="group"`)
	if strings.Contains(body, `value="group:r.1.2"`) {
		t.Fatal("a fourth level is offered")
	}
	body, _ = e.send(t, c, "/admin/segments", segForm(c, "remove:r.0"), http.StatusOK)
	mustContain(t, body, `name="n.r.0.type" value="group"`)
	if strings.Contains(body, `value="platform"`+`>`+"\n  <div") || strings.Contains(body, "n.r.1.type") {
		t.Fatal("not removed")
	}
	body, _ = e.send(t, c, "/admin/segments", segForm(c, "add:r.9"), http.StatusOK)
	mustContain(t, body, "no longer matches the form")

	// A rejected form says where and keeps the text.
	form = segForm(c, "review")
	form.Set("name", " ")
	form.Set("n.r.1.0.times", "many")
	form.Set("n.r.1.0.days", "120")
	form.Set("n.r.1.1.number", "1; DROP TABLE users")
	body, _ = e.send(t, c, "/admin/segments", form, http.StatusBadRequest)
	mustContain(t, body, "give the segment a name", "times must be a whole number", "events are kept 90 days", "the balance must be a whole number",
		`value="many"`, `value="120"`, `value="1; DROP TABLE users"`)
	// An empty group.
	form = url.Values{"csrf": {csrfToken(c.Value)}, "id": {"0"}, "revision": {"0"}, "name": {"x"}, "do": {"count"}, "n.r.type": {"group"}, "n.r.match": {"all"}}
	body, _ = e.send(t, c, "/admin/segments", form, http.StatusBadRequest)
	mustContain(t, body, "an empty group is not allowed")

	// Forms this page never made.
	for name, value := range map[string]string{"n.r.type": "platform", "n.r.0.type": "sql", "id": "x", "n.r.1.1.0.0.0.type": "group"} {
		form := segForm(c, "count")
		form.Set(name, value)
		if name == "n.r.1.1.0.0.0.type" {
			form.Set("n.r.1.1.type", "group")
			form.Set("n.r.1.1.0.type", "group")
			form.Set("n.r.1.1.0.0.type", "group")
		}
		e.send(t, c, "/admin/segments", form, http.StatusBadRequest)
	}
	bad := url.Values{"csrf": {csrfToken(c.Value)}, "id": {"0"}, "revision": {"0"}, "name": {"x"}, "nonce": {strings.Repeat("a", 32)},
		"definition": {`{"version":1,"root":{"match":"all","items":[]}}`}}
	e.send(t, c, "/admin/segments/apply", bad, http.StatusBadRequest)
}

func TestSegments_AUsedSegmentIsNotDeletedAndAnUnreadableOneOnlyDeleted(t *testing.T) {
	e := newEnv(t, func(cfg *Config) {
		cfg.Segments = segment.NewService(cfg.Source.(segment.Store), cfg.Clock, segment.WithUsage(
			func(context.Context, *sql.Tx, int64) ([]string, error) { return []string{"campaign Win back"}, nil }))
	})
	c := e.login(t)
	if _, err := e.db.Write.ExecContext(t.Context(), `INSERT INTO segments (name, definition, created_at, created_by, updated_at, updated_by)
		VALUES ('future', '{"version":9}', 1, 'a', 1, 'a')`); err != nil {
		t.Fatal(err)
	}
	mustContain(t, e.get(t, c, "/admin/segments"), "future", "(can not be read)")
	mustContain(t, e.get(t, c, "/admin/segments/edit?id=1"), "can not be read by this version", "Review deletion")
	mustContain(t, e.get(t, c, "/admin/segments/new?from=1"), "nothing to copy")
	form := url.Values{"csrf": {csrfToken(c.Value)}, "id": {"1"}, "revision": {"1"}, "nonce": {strings.Repeat("c", 32)}}
	e.send(t, c, "/admin/segments/delete", form, http.StatusConflict)
	body, _ := e.send(t, c, "/admin/segments/delete/apply", form, http.StatusConflict)
	mustContain(t, body, "can not be read")
}

func TestSegments_FromAFunnel(t *testing.T) {
	e := newEnv(t)
	e.seedJourney(t)
	c := e.login(t)
	body := e.get(t, c, "/admin/journeys?view=funnel")
	mustContain(t, body, "1. screen rewards")
	// seedJourney stops before reward_redeemed: one person left at step 4.
	link := "/admin/segments/new?days=7&did=screen%3Arewards&did=cart_added&did=screen%3Acart&not=reward_redeemed"
	mustContain(t, body, strings.ReplaceAll(link, "&", "&amp;"))
	body = e.get(t, c, link)
	mustContain(t, body, `value="Dropped before reward_redeemed"`, "Made from a funnel", `<dt>Real accounts</dt><dd class="value">1</dd>`,
		"did not do reward_redeemed in 7 days")
	// Nonsense in the URL gives an empty form.
	body = e.get(t, c, "/admin/segments/new?not=nonsense&did=x&days=9000")
	if strings.Contains(body, "Made from a funnel") {
		t.Fatal("prefilled")
	}
	if rec := e.do(http.MethodGet, "/admin/segments/new?from="+strconv.Itoa(99), nil, cookie(c)); rec.Code != http.StatusNotFound {
		t.Fatal(rec.Code)
	}
}

// The largest definition still fits the size limit of a posted form.
func TestSegments_TheLargestOneCanBeSaved(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	form := url.Values{"csrf": {csrfToken(c.Value)}, "id": {"0"}, "revision": {"0"}, "name": {strings.Repeat("é", segment.MaxName)},
		"do": {"review"}, "n.r.type": {"group"}, "n.r.match": {"any"}}
	for i := range segment.MaxConditions {
		p := "n.r." + strconv.Itoa(i) + "."
		form.Set(p+"type", "did")
		form.Set(p+"event", "payment_succeeded:subscription_purchase")
		form.Set(p+"times", "1000")
		form.Set(p+"days", "90")
	}
	body, _ := e.send(t, c, "/admin/segments", form, http.StatusOK)
	e.send(t, c, "/admin/segments/apply", formOf(t, body, "/admin/segments/apply"), http.StatusSeeOther)
}
