package server

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/auth"
)

// NonceField finds the nonce of a confirmation step.
var NonceField = regexp.MustCompile(`name="nonce" value="([0-9a-f]{32})"`)

// Nonce posts step one and returns the nonce of step two.
func (e *Env) Nonce(t *testing.T, c *http.Cookie, path string, form url.Values) string {
	t.Helper()
	code, body, _ := e.Post(c, path, form)
	m := NonceField.FindStringSubmatch(body)
	if code != http.StatusOK || m == nil {
		t.Fatalf("review %s: %d %s", path, code, body)
	}
	return m[1]
}

// Confirm posts step one and returns the hidden fields of step two.
func (e *Env) Confirm(t *testing.T, c *http.Cookie, path, action string, form url.Values) url.Values {
	t.Helper()
	body, _ := e.Send(t, c, path, form, http.StatusOK)
	MustContain(t, body, `data-dialog-content`, "data-cancel")
	return FormOf(t, body, action)
}

// inputs finds the hidden fields of a form.
var inputs = regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`)

// FormOf returns the hidden fields of the form posting to action.
func FormOf(t *testing.T, body, action string) url.Values {
	t.Helper()
	_, rest, ok := strings.Cut(body, `action="`+action+`"`)
	if !ok {
		t.Fatalf("no form posting to %s", action)
	}
	rest, _, _ = strings.Cut(rest, "</form>")
	v := url.Values{}
	for _, m := range inputs.FindAllStringSubmatch(rest, -1) {
		v.Add(m[1], html.UnescapeString(m[2]))
	}
	return v
}

// AppValues is the app version form.
func AppValues(token, platform, minVersion, latest, updateURL string) url.Values {
	return url.Values{"csrf": {token}, "platform": {platform}, "min": {minVersion}, "latest": {latest}, "url": {updateURL}}
}

// FlagValues is the form of the flag "quiz" at percent.
func FlagValues(token, percent string) url.Values {
	return url.Values{"csrf": {token}, "key": {"quiz"}, "enabled": {"on"}, "android": {"on"}, "min_android": {"1.7.0"}, "min_ios": {""}, "percent": {percent}}
}

// CampaignFields is a new behaviour campaign as the form posts it.
func CampaignFields(c *http.Cookie) url.Values {
	return url.Values{"csrf": {auth.CSRFToken(c.Value)}, "id": {"0"}, "revision": {"0"}, "name": {"Cart reminder"}, "kind": {"behaviour"},
		"segment": {"0"}, "trigger": {"cart_added"}, "wait": {"30"}, "goal": {"reward_redeemed"}, "category": {"promotion"},
		"template": {"popup"}, "expiry": {"24"}, "channel_inapp": {"on"}, "link": {"rewards/cart"}, "image_url": {"https://example.com/card.png"},
		"vi_title": {"Quà vẫn chờ {ten}"}, "vi_body": {"Còn {ten_qua} trong giỏ"}, "vi_button": {"Xem giỏ"},
		"vi_fallback_ten": {"bạn"}, "vi_fallback_ten_qua": {"một thẻ"}}
}

// SegForm is a new segment: platform is android AND (did cart_added OR credit at most 0).
func SegForm(c *http.Cookie, do string) url.Values {
	return url.Values{"csrf": {auth.CSRFToken(c.Value)}, "id": {"0"}, "revision": {"0"}, "name": {"Cart people"}, "do": {do},
		"n.r.type": {"group"}, "n.r.match": {"all"},
		"n.r.0.type": {"platform"}, "n.r.0.op": {"is"}, "n.r.0.value": {"android"},
		"n.r.1.type": {"group"}, "n.r.1.match": {"any"},
		"n.r.1.0.type": {"did"}, "n.r.1.0.event": {"cart_added"}, "n.r.1.0.times": {"1"}, "n.r.1.0.days": {"7"},
		"n.r.1.1.type": {"credit"}, "n.r.1.1.op": {"at_most"}, "n.r.1.1.number": {"0"},
	}
}
