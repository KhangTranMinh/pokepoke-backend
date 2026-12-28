package payment_test

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

var (
	filledField = regexp.MustCompile(`name="(number|holder|expiry|cvv|code)"[^>]* value="([^"]*)"`)
	cardLink    = regexp.MustCompile(`href="\?card=(\d+)"`)
)

// filled returns what the visible fields of a page hold.
func filled(body string) url.Values {
	v := url.Values{}
	for _, m := range filledField.FindAllStringSubmatch(body, -1) {
		v.Set(m[1], html.UnescapeString(m[2]))
	}
	return v
}

func TestPage_PickedTestCardPaysWithoutTyping(t *testing.T) {
	e := newEnv(t, "u1")
	id, page := e.buy("u1", reqA, "credit_300")
	_, body := e.get(page, "vi")
	has(t, body, `popovertarget="cards"`, "Chọn thẻ thử", "TEST NO FUNDS · 0301", "Số dư 100.000.000đ")
	if n := len(cardLink.FindAllString(body, -1)); n != 8 {
		t.Fatal("cards offered", n)
	}
	if got := filled(body); got.Get("number")+got.Get("cvv") != "" {
		t.Fatal("filled before a card was picked", got)
	}
	_, body = e.get(page+"?card=1", "vi")
	got := filled(body)
	if got.Get("number") != cardOK.number || got.Get("holder") != cardOK.holder || got.Get("expiry") != cardOK.expiry || got.Get("cvv") != cardOK.cvv {
		t.Fatal(got)
	}
	got.Set("action", "card")
	has(t, e.send(page, got), "Payment successful")
	e.paidOnce("u1", id)
}

func TestPage_EveryOfferedCardIsAccepted(t *testing.T) {
	e := newEnv(t, "u0", "u1", "u2", "u3", "u4", "u5", "u6", "u7", "u8")
	_, page := e.buy("u0", reqA, "credit_300")
	_, body := e.get(page, "en")
	for _, m := range cardLink.FindAllStringSubmatch(body, -1) {
		_, page := e.buy("u"+m[1], reqA, "credit_300")
		_, body := e.get(page+"?card="+m[1], "en")
		v := filled(body)
		v.Set("action", "card")
		if body := e.send(page, v); strings.Contains(body, "The card details are not correct") || strings.Contains(body, "are accepted") {
			t.Fatal("card", m[1], v)
		}
	}
}

func TestPage_CodeOfTheCardIsFilledIn(t *testing.T) {
	e := newEnv(t, "u1")
	id, page := e.buy("u1", reqA, "credit_300")
	v := filled(e.payWith(page, cardOTP))
	if v.Get("code") != "246810" {
		t.Fatal(v)
	}
	has(t, e.code(page, v.Get("code")), "Payment successful")
	e.paidOnce("u1", id)
}

func TestPage_UnknownPickedCardFillsNothing(t *testing.T) {
	e := newEnv(t, "u1")
	_, page := e.buy("u1", reqA, "credit_300")
	for _, card := range []string{"99", "x", "", "1%20OR%201"} {
		code, body := e.get(page+"?card="+card, "en")
		if v := filled(body); code != http.StatusOK || v.Get("number") != "" {
			t.Fatal(card, code, v)
		}
	}
}

func TestPage_ProdOffersNoTestCards(t *testing.T) {
	e := newEnv(t, "u1")
	e.prod = true
	e.start()
	_, page := e.buy("u1", reqA, "credit_300")
	_, body := e.get(page+"?card=1", "en")
	for _, secret := range []string{"popovertarget", "?card=", "TEST SUCCESS", "0000 0103"} {
		if strings.Contains(body, secret) {
			t.Fatalf("prod page has %q:\n%s", secret, body)
		}
	}
	if v := filled(e.payWith(page, cardOTP)); v.Get("code") != "" {
		t.Fatal(v)
	}
}
