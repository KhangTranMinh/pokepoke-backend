package tcgdex

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// rt is the whole network of a test: nothing leaves the process.
type rt func(*http.Request) (*http.Response, error)

func (f rt) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func reply(status int, body []byte, header ...string) *http.Response {
	h := http.Header{}
	for i := 0; i+1 < len(header); i += 2 {
		h.Set(header[i], header[i+1])
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(bytes.NewReader(body))}
}

// fake answers every request with f and records the URLs.
func fake(f func(r *http.Request) *http.Response) (*Client, *[]string) {
	seen := &[]string{}
	return NewClient("pokepoke-backend/test", WithBackoff(time.Millisecond), WithTransport(rt(func(r *http.Request) (*http.Response, error) {
		*seen = append(*seen, r.URL.String())
		if r.Header.Get("User-Agent") != "pokepoke-backend/test" {
			return reply(http.StatusBadRequest, nil), nil
		}
		return f(r), nil
	}))), seen
}

func sample(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	img.Set(1, 1, color.NRGBA{R: 255, A: 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestSearch_AsksTCGdexAndKeepsCardsWithAnImageOfItsHost(t *testing.T) {
	c, seen := fake(func(*http.Request) *http.Response { return reply(200, sample(t, "search_charizard.json")) })
	cards, err := c.Search(t.Context(), "char&izard", 2, 24)
	if err != nil {
		t.Fatal(err)
	}
	// The sample has cards without an image; they are left out.
	if len(cards) != 17 || cards[0].ID != "pl4-1" || cards[0].Image != "https://assets.tcgdex.net/en/pl/pl4/1" {
		t.Fatalf("%d cards, first %+v", len(cards), cards[0])
	}
	want := "https://api.tcgdex.net/v2/en/cards?image=notnull%3A&name=char%26izard&pagination%3AitemsPerPage=24&pagination%3Apage=2"
	if (*seen)[0] != want {
		t.Fatalf("url %s", (*seen)[0])
	}

	c, _ = fake(func(*http.Request) *http.Response {
		return reply(200, []byte(`[{"id":"a-1","name":"x","image":"https://evil.test/a"},{"id":"a/../2","name":"x","image":"https://assets.tcgdex.net/en/a/b/2"}]`))
	})
	if cards, err = c.Search(t.Context(), "x", 1, 24); err != nil || len(cards) != 0 {
		t.Fatal(cards, err)
	}
}

func TestCard_ReadsTheSampleAndRefusesOtherAnswers(t *testing.T) {
	c, seen := fake(func(r *http.Request) *http.Response {
		switch r.URL.Path {
		case "/v2/en/cards/base1-4":
			return reply(200, sample(t, "card_base1-4.json"))
		case "/v2/en/cards/exu-?":
			return reply(200, []byte(`{"id":"exu-?","name":"Unown"}`))
		case "/v2/en/cards/other-1":
			return reply(200, sample(t, "card_base1-4.json"))
		case "/v2/en/cards/html-1":
			return reply(200, []byte("<html>"))
		}
		return reply(404, sample(t, "not_found.json"))
	})
	card, err := c.Card(t.Context(), "base1-4")
	if err != nil || card.Name != "Charizard" || card.Rarity != "Rare" || card.Set.Name != "Base Set" || card.Image != "https://assets.tcgdex.net/en/base/base1/4" {
		t.Fatalf("%+v %v", card, err)
	}
	if _, err := c.Card(t.Context(), "exu-?"); err != nil || !strings.HasSuffix((*seen)[1], "/cards/exu-%3F") {
		t.Fatal(err, *seen)
	}
	if _, err := c.Card(t.Context(), "nope-999"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	for _, id := range []string{"other-1", "html-1"} {
		if _, err := c.Card(t.Context(), id); err == nil {
			t.Error("accepted", id)
		}
	}
	n := len(*seen)
	for _, id := range []string{"", "..", "../sets", "a/b", "a b", strings.Repeat("a", 65)} {
		if _, err := c.Card(t.Context(), id); !errors.Is(err, ErrNotFound) {
			t.Error(id, err)
		}
	}
	if len(*seen) != n {
		t.Error("a bad id was requested", (*seen)[n:])
	}
}

func TestClient_RetriesOnlyWhatMayPass(t *testing.T) {
	for _, tc := range []struct {
		name  string
		codes []int
		calls int
		ok    bool
	}{
		{"5xx then fine", []int{503, 429, 200}, 3, true},
		{"gives up", []int{500, 500, 500, 200}, 3, false},
		{"client error", []int{400, 200}, 1, false},
		{"not found", []int{404, 200}, 1, false},
	} {
		n := 0
		c, seen := fake(func(*http.Request) *http.Response { n++; return reply(tc.codes[n-1], []byte(`[]`)) })
		_, err := c.Search(t.Context(), "a", 1, 1)
		if (err == nil) != tc.ok || len(*seen) != tc.calls {
			t.Errorf("%s: err %v, %d calls", tc.name, err, len(*seen))
		}
	}

	calls := 0
	c := NewClient("x", WithBackoff(time.Millisecond), WithTransport(rt(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("connection reset")
	})))
	if _, err := c.Search(t.Context(), "a", 1, 1); err == nil || calls != 3 {
		t.Fatal(err, calls)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	calls = 0
	if _, err := c.Search(ctx, "a", 1, 1); err == nil || calls > 1 {
		t.Fatal("cancelled:", err, calls)
	}
}

func TestClient_RedirectsStayOnTheHostAndHTTPS(t *testing.T) {
	for _, to := range []string{"https://evil.test/x.png", "https://api.tcgdex.net/x", "http://assets.tcgdex.net/x.png", "https://assets.tcgdex.net:8443/x.png"} {
		c, seen := fake(func(*http.Request) *http.Response { return reply(302, nil, "Location", to) })
		if _, err := c.Image(t.Context(), "https://assets.tcgdex.net/en/base/base1/4"); err == nil || len(*seen) != 1 {
			t.Error(to, err, *seen)
		}
	}
	art := pngOf(t, 600, 825)
	c, _ := fake(func(r *http.Request) *http.Response {
		if r.URL.Path == "/moved.png" {
			return reply(200, art)
		}
		return reply(302, nil, "Location", "https://assets.tcgdex.net/moved.png")
	})
	if got, err := c.Image(t.Context(), "https://assets.tcgdex.net/en/base/base1/4"); err != nil || !bytes.Equal(got, art) {
		t.Fatal(err)
	}
}

func TestImage_OnlyAPlausiblePNGFromTheAssetsHost(t *testing.T) {
	var body []byte
	c, seen := fake(func(*http.Request) *http.Response { return reply(200, body) })
	const base = "https://assets.tcgdex.net/en/sv/sv03.5/006"
	body = pngOf(t, 600, 825)
	if _, err := c.Image(t.Context(), base); err != nil || (*seen)[0] != base+"/high.png" {
		t.Fatal(err, *seen)
	}
	truncated := pngOf(t, 600, 825)
	for name, b := range map[string][]byte{
		"html": []byte("<html></html>"), "tiny": pngOf(t, 10, 10), "huge side": pngOf(t, 3000, 200), "truncated": truncated[:len(truncated)/2],
	} {
		body = b
		if _, err := c.Image(t.Context(), base); !errors.Is(err, ErrBadImage) {
			t.Error(name, err)
		}
	}
	body = make([]byte, MaxImageBytes+1)
	if _, err := c.Image(t.Context(), base); err == nil {
		t.Error("over the limit")
	}
	n := len(*seen)
	for _, bad := range []string{
		"", "http://assets.tcgdex.net/en/a/b", "https://evil.test/en/a/b", "https://assets.tcgdex.net.evil.test/en/a/b",
		"https://user@assets.tcgdex.net/en/a/b", "https://assets.tcgdex.net:444/en/a/b", "https://assets.tcgdex.net/en/a/b?x=1",
		"https://assets.tcgdex.net/en/../b", "https://assets.tcgdex.net/en/a%2Fb/c",
	} {
		if _, err := c.Image(t.Context(), bad); !errors.Is(err, ErrNoImage) {
			t.Error(bad, err)
		}
	}
	if len(*seen) != n {
		t.Error("a refused URL was requested", (*seen)[n:])
	}
}
