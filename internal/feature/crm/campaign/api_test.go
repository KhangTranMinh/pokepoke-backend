package campaign_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/campaign"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
)

// outOfCredit is "credit_depleted, at once".
func outOfCredit() campaign.Definition {
	d := behaviour("out of credit")
	d.Trigger, d.Wait, d.Goal, d.Link = events.CreditDepleted, 0, events.QuizAnswered, "quiz"
	return d
}

func TestZeroWait_TheSameResponseCarriesTheHeader(t *testing.T) {
	e := newEnv(t)
	e.user("ash", "vi")
	e.user("bob", "vi")
	e.start(outOfCredit())
	if h := pendingHeader(e.call("ash", "GET", "/v1/me/anything", "")); h != "" {
		t.Fatal("header before anything")
	}
	rec := e.call("ash", "POST", "/do/credit_depleted", "")
	if rec.Code != http.StatusNoContent || pendingHeader(rec) != "1" {
		t.Fatal(rec.Code, pendingHeader(rec), e.entries("ash"))
	}
	// Only for that account, on any authenticated API, never on the list itself.
	if pendingHeader(e.call("bob", "GET", "/v1/me/anything", "")) != "" || pendingHeader(e.call("", "GET", "/health/live", "")) != "" {
		t.Fatal("header leaked")
	}
	if pendingHeader(e.call("ash", "GET", "/v1/me/anything", "")) != "1" || pendingHeader(e.call("ash", "GET", "/v1/me/message-preferences", "")) != "1" {
		t.Fatal("header missing")
	}
	e.setFlag(false)
	if pendingHeader(e.call("ash", "GET", "/v1/me/anything", "")) != "" {
		t.Fatal("header with the flag off")
	}
	list := e.call("ash", "GET", "/v1/me/inapp-messages", "")
	if list.Code != http.StatusOK || list.Body.String() != "{\"items\":[]}\n" {
		t.Fatal(list.Code, list.Body)
	}
	e.setFlag(true)
	list = e.call("ash", "GET", "/v1/me/inapp-messages", "")
	if pendingHeader(list) != "" || list.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal(list.Header())
	}
	e.run()
	if got := e.entries("ash"); got != "sent" {
		t.Fatal("twice", got)
	}
	e.clk.Advance(25 * time.Hour)
	if pendingHeader(e.call("ash", "GET", "/v1/me/anything", "")) != "" {
		t.Fatal("header after expiry")
	}
}

func TestActions_ShownTwiceIsOneEventAndOthersAre404(t *testing.T) {
	e := newEnv(t)
	e.user("ash", "en-US")
	e.user("bob", "vi")
	d := outOfCredit()
	d.ImageURL = "https://example.com/a.png"
	d.Content.EN = campaign.Text{Title: "Out of credit", Body: "Hi {ten}", Button: "Quiz", Fallbacks: map[string]string{campaign.VarName: "there"}}
	e.start(d)
	e.call("ash", "POST", "/do/credit_depleted", "")
	var list struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(e.call("ash", "GET", "/v1/me/inapp-messages", "").Body.Bytes(), &list); err != nil || len(list.Items) != 1 {
		t.Fatal(list, err)
	}
	m := list.Items[0]
	if m["title"] != "Out of credit" || m["body"] != "Hi Ash ash" || m["buttonText"] != "Quiz" || m["link"] != "quiz" ||
		m["imageUrl"] != "https://example.com/a.png" || m["template"] != "popup" || m["category"] != "service" || m["expiresAt"] == "" {
		t.Fatal(m)
	}
	path := "/v1/me/inapp-messages/" + m["id"].(string) + "/actions"
	for _, c := range []struct {
		user, path, body string
		status           int
	}{
		{"bob", path, `{"action":"shown"}`, http.StatusNotFound},
		{"ash", "/v1/me/inapp-messages/nope/actions", `{"action":"shown"}`, http.StatusNotFound},
		{"ash", "/v1/me/inapp-messages/0194a0b1-3c5d-7a10-8b1e-2f3a4b5c6d7e/actions", `{"action":"shown"}`, http.StatusNotFound},
		{"ash", path, `{"action":"opened"}`, http.StatusBadRequest},
		{"", path, `{"action":"shown"}`, http.StatusUnauthorized},
		{"ash", path, `{"action":"shown"}`, http.StatusNoContent},
		{"ash", path, `{"action":"shown"}`, http.StatusNoContent},
		{"ash", path, `{"action":"clicked"}`, http.StatusNoContent},
		{"ash", path, `{"action":"dismissed"}`, http.StatusNoContent},
	} {
		if rec := e.call(c.user, "POST", c.path, c.body); rec.Code != c.status {
			t.Fatal(c, rec.Code, rec.Body)
		}
	}
	for _, name := range []string{events.InAppShown, events.InAppClicked, events.InAppDismissed} {
		n := e.count("SELECT COUNT(*) FROM events WHERE name = ? AND user_id = 'ash' AND json_extract(properties, '$.messageId') = ? AND json_extract(properties, '$.campaignId') = 1",
			name, m["id"])
		if n != 1 {
			t.Fatal(name, n)
		}
	}
	if got := e.inbox("ash"); len(got) != 0 || e.svc.Pending("ash") {
		t.Fatal("shown message comes again", got)
	}
}

func TestMessages_ServiceFirstAndAtMostFive(t *testing.T) {
	e := newEnv(t)
	e.testAccount(e.user("ash", "vi"))
	for i, name := range []string{"a", "b", "c", "d", "e", "f"} {
		d := outOfCredit()
		d.Name = name
		if i == 0 {
			d.Name = "service"
		} else {
			d.Category = campaign.CategoryPromotion
		}
		e.start(d)
		e.clk.Advance(time.Second)
	}
	e.call("ash", "POST", "/do/credit_depleted", "")
	m := e.inbox("ash")
	if len(m) != 5 || m[0].Category != campaign.CategoryService || m[1].Category != campaign.CategoryPromotion {
		t.Fatal(m)
	}
}

func TestPreferences_API(t *testing.T) {
	e := newEnv(t)
	e.user("ash", "vi")
	get := func() string { return e.call("ash", "GET", "/v1/me/message-preferences", "").Body.String() }
	if get() != "{\"promotions\":true}\n" {
		t.Fatal(get())
	}
	for _, body := range []string{`{}`, `{"promotions":"no"}`, `x`} {
		if rec := e.call("ash", "PUT", "/v1/me/message-preferences", body); rec.Code != http.StatusBadRequest {
			t.Fatal(body, rec.Code)
		}
	}
	if rec := e.call("ash", "PUT", "/v1/me/message-preferences", `{"promotions":false}`); rec.Code != http.StatusOK || get() != "{\"promotions\":false}\n" {
		t.Fatal(rec.Code, get())
	}
	if rec := e.call("ghost", "PUT", "/v1/me/message-preferences", `{"promotions":false}`); rec.Code != http.StatusUnauthorized {
		t.Fatal(rec.Code)
	}
}

func TestSendTestAndPreview(t *testing.T) {
	e := newEnv(t)
	e.testAccount(e.user("qa", "vi"))
	e.user("ash", "vi")
	d := behaviour("cart")
	d.Category = campaign.CategoryPromotion
	id, err := e.svc.Save(t.Context(), campaign.Change{Definition: d, Actor: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.Preview(t.Context(), id, "")
	if err != nil || len(p.Texts) != 1 || p.Texts[0].Body != "Chào An, còn 120 credit" {
		t.Fatal(p, err)
	}
	p, err = e.svc.Preview(t.Context(), id, "qa")
	if err != nil || p.Texts[0].Body != "Chào Ash qa, còn vài credit" || len(p.Texts[0].Empty) != 1 {
		t.Fatal(p.Texts, err)
	}
	if _, err := e.svc.Preview(t.Context(), id, "ash"); !errors.Is(err, campaign.ErrNotTestAccount) {
		t.Fatal(err)
	}
	if err := e.svc.SendTest(t.Context(), id, "ash", true, false); !errors.Is(err, campaign.ErrNotTestAccount) {
		t.Fatal(err)
	}
	// A draft, and promotions switched off: a test still arrives.
	if err := e.svc.SetPromotions(t.Context(), "qa", false); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SendTest(t.Context(), id, "qa", true, false); err != nil {
		t.Fatal(err)
	}
	if len(e.inbox("qa")) != 1 || pendingHeader(e.call("qa", "GET", "/v1/me/anything", "")) != "1" {
		t.Fatal("test message missing")
	}
	list, err := e.svc.List(t.Context())
	if err != nil || list[0].Numbers != (campaign.Numbers{}) {
		t.Fatal("a test is counted", list[0].Numbers, err)
	}
	e.stop(true)
	if err := e.svc.SendTest(t.Context(), id, "qa", true, false); !errors.Is(err, campaign.ErrStopped) || len(e.inbox("qa")) != 0 {
		t.Fatal(err)
	}
}

func TestSave_Validation(t *testing.T) {
	e := newEnv(t)
	for field, change := range map[string]func(d *campaign.Definition){
		"name":                  func(d *campaign.Definition) { d.Name = " " },
		"kind":                  func(d *campaign.Definition) { d.Kind = "daily" },
		"segment":               func(d *campaign.Definition) { d.SegmentID = 99 },
		"trigger":               func(d *campaign.Definition) { d.Trigger = events.InAppShown },
		"wait":                  func(d *campaign.Definition) { d.Wait = 31 * 24 * time.Hour },
		"goal":                  func(d *campaign.Definition) { d.Goal = d.Trigger },
		"category":              func(d *campaign.Definition) { d.Category = "" },
		"template":              func(d *campaign.Definition) { d.Template = "full" },
		"link":                  func(d *campaign.Definition) { d.Link = "https://example.com" },
		"image_url":             func(d *campaign.Definition) { d.ImageURL = "http://example.com/a.png" },
		"expiry":                func(d *campaign.Definition) { d.Expiry = time.Minute },
		"channel":               func(d *campaign.Definition) { d.InApp = false },
		"vi_title":              func(d *campaign.Definition) { d.Content.VI.Title = "Chào {name}" },
		"vi_body":               func(d *campaign.Definition) { d.Content.VI.Body = "{ten" },
		"vi_button":             func(d *campaign.Definition) { d.Content.VI.Button = "" },
		"vi_fallback_ten":       func(d *campaign.Definition) { delete(d.Content.VI.Fallbacks, "ten") },
		"vi_fallback_so_credit": func(d *campaign.Definition) { d.Content.VI.Fallbacks["so_credit"] = "{ten}" },
		"en_body":               func(d *campaign.Definition) { d.Content.EN.Title = "Hi" },
	} {
		d := behaviour("x")
		change(&d)
		if _, err := e.svc.Save(t.Context(), campaign.Change{Definition: d}); !isInvalid(err, field) {
			t.Error(field, err)
		}
	}
	if _, err := e.svc.Save(t.Context(), campaign.Change{Definition: behaviour("x")}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Save(t.Context(), campaign.Change{Definition: behaviour("X")}); !errors.Is(err, campaign.ErrNameTaken) {
		t.Fatal(err)
	}
}

func TestStatusAndEditRules(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	id := e.start(behaviour("cart"))
	c, _ := e.svc.Get(ctx, id)
	change := campaign.Change{ID: id, Revision: c.Revision, Definition: c.Definition}
	if _, err := e.svc.Save(ctx, change); !errors.Is(err, campaign.ErrStatus) {
		t.Fatal("edited a running campaign", err)
	}
	if err := e.svc.SetStatus(ctx, id, c.Revision, campaign.ActionStart, "a"); !errors.Is(err, campaign.ErrStatus) {
		t.Fatal(err)
	}
	e.status(id, campaign.ActionPause)
	if err := e.svc.SetStatus(ctx, id, c.Revision, campaign.ActionEnd, "a"); !errors.Is(err, campaign.ErrStale) {
		t.Fatal(err)
	}
	c, _ = e.svc.Get(ctx, id)
	change = campaign.Change{ID: id, Revision: c.Revision, Definition: c.Definition}
	change.Wait = time.Hour
	if _, err := e.svc.Save(ctx, change); !isInvalid(err, "wait") {
		t.Fatal(err)
	}
	change.Wait, change.Content.VI.Title = c.Wait, "Mới"
	if _, err := e.svc.Save(ctx, change); err != nil {
		t.Fatal(err)
	}
	e.status(id, campaign.ActionEnd)
	c, _ = e.svc.Get(ctx, id)
	if err := e.svc.SetStatus(ctx, id, c.Revision, campaign.ActionStart, "a"); !errors.Is(err, campaign.ErrStatus) {
		t.Fatal(err)
	}
	late := behaviour("late")
	late.Kind, late.Trigger, late.Wait, late.Goal, late.SegmentID = campaign.KindOnce, "", 0, "", e.everyone()
	late.SendAt = e.clk.Now().Add(-48 * time.Hour)
	lateID, err := e.svc.Save(ctx, campaign.Change{Definition: late})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetStatus(ctx, lateID, 1, campaign.ActionStart, "a"); !errors.Is(err, campaign.ErrTooLate) {
		t.Fatal(err)
	}
}
