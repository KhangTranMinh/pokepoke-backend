package admin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/rewards/tcgdex"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// fakeCards is TCGdex for the dashboard tests.
type fakeCards struct {
	mu   sync.Mutex
	art  []byte
	err  error
	page int
}

func (f *fakeCards) Search(_ context.Context, name string, page, _ int) ([]tcgdex.Brief, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.page = page
	if name == "nothing" {
		return nil, f.err
	}
	return []tcgdex.Brief{{ID: "base1-4", Name: "Charizard <b>", Image: "https://assets.tcgdex.net/en/base/base1/4"}}, f.err
}

func (f *fakeCards) Card(_ context.Context, id string) (tcgdex.Card, error) {
	if id != "base1-4" {
		return tcgdex.Card{}, tcgdex.ErrNotFound
	}
	c := tcgdex.Card{Brief: tcgdex.Brief{ID: id, Name: "Charizard", Image: "https://assets.tcgdex.net/en/base/base1/4"}, Rarity: "Rare"}
	c.Set.Name = "Base Set"
	f.mu.Lock()
	defer f.mu.Unlock()
	return c, f.err
}

func (f *fakeCards) Image(context.Context, string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.art, f.err
}

func (f *fakeCards) fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

func (e *env) rewardList(t *testing.T) []db.RewardStats {
	t.Helper()
	list, err := e.db.Rewards(t.Context(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func (e *env) csp(t *testing.T, c *http.Cookie, path string) string {
	t.Helper()
	return e.do(http.MethodGet, path, nil, cookie(c)).Header().Get("Content-Security-Policy")
}

const (
	ownImages    = "img-src 'self' " + baseURL
	tcgdexImages = "img-src 'self' https://assets.tcgdex.net " + baseURL
)

func TestRewards_SearchAndAddOnce(t *testing.T) {
	e := newEnv(t)
	if err := e.images.EnsurePlaceholder(); err != nil {
		t.Fatal(err)
	}
	c := e.login(t)
	mustContain(t, e.get(t, c, "/admin/rewards"), `href="/admin/rewards" class="active"`, "No rewards yet.", "Nothing was redeemed yet.", "Search cards")
	// Only the pages that show TCGdex cards may load images from TCGdex.
	for path, want := range map[string]string{
		"/admin/rewards": ownImages, "/admin/rewards?q=char": tcgdexImages, "/admin/rewards?card=base1-4": tcgdexImages,
	} {
		if got := e.csp(t, c, path); !strings.HasSuffix(got, want) {
			t.Error(path, got)
		}
	}
	if got := e.csp(t, c, "/admin"); strings.Contains(got, "tcgdex") {
		t.Error(got)
	}
	body := e.get(t, c, "/admin/rewards?q=char&page=2")
	mustContain(t, body, `src="https://assets.tcgdex.net/en/base/base1/4/low.webp"`, "Charizard &lt;b&gt;", "card=base1-4", "Previous cards")
	if e.cards.page != 2 || strings.Contains(body, "More cards") {
		t.Error("paging")
	}
	mustContain(t, e.get(t, c, "/admin/rewards?q=nothing"), "No card with an image")
	mustContain(t, e.get(t, c, "/admin/rewards?card=base1-4"), "New reward: Charizard", "TCGdex rarity “Rare”", `<option value="rare" selected>`, `value="300"`, "set Base Set")

	form := url.Values{"csrf": {e.csrf(t, c)}, "card": {"base1-4"}, "name": {" Charizard "}, "rarity": {"ultra_rare"}, "price": {"500"}, "stock": {"x"}}
	if code, body, _ := e.post(c, "/admin/rewards", form); code != http.StatusBadRequest || !strings.Contains(body, "Stock must be") {
		t.Fatal(code)
	}
	form.Set("stock", "3")
	form.Set("price", "0")
	if code, body, _ := e.post(c, "/admin/rewards", form); code != http.StatusBadRequest || !strings.Contains(body, "price from 1") {
		t.Fatal(code)
	}
	form.Set("price", "500")
	form.Set("nonce", e.nonce(t, c, "/admin/rewards", form))
	if len(e.rewardList(t)) != 0 {
		t.Fatal("review added a reward")
	}
	for i, done := range []string{"created", "duplicate"} {
		code, _, loc := e.post(c, "/admin/rewards/apply", form)
		if code != http.StatusSeeOther || loc != "/admin/rewards?done="+done+"&id=1" {
			t.Fatalf("apply %d: %d %q", i, code, loc)
		}
	}
	list := e.rewardList(t)
	if len(list) != 1 || list[0].Enabled || list[0].Name != "Charizard" || list[0].Rarity != "ultra_rare" || list[0].Stock != 3 || list[0].Price != 500 {
		t.Fatalf("%+v", list)
	}
	mustContain(t, e.get(t, c, "/admin/rewards?id=1&done=created"), "Added, switched off", baseURL+"/images/cards/"+list[0].ImageFile, "3 in stock")
	mustContain(t, e.get(t, c, "/admin/rewards"), baseURL+"/images/cards/"+list[0].ImageFile, "Base Set · base1-4")
	mustContain(t, e.get(t, c, "/admin/rewards?q=char"), "Reward #1")
	// The same card again, with a new form.
	form.Set("nonce", strings.Repeat("a", 32))
	if code, body, _ := e.post(c, "/admin/rewards/apply", form); code != http.StatusBadRequest || !strings.Contains(body, "already is a reward") {
		t.Fatal(code)
	}
	form.Set("nonce", "x")
	if code, _, _ := e.post(c, "/admin/rewards/apply", form); code != http.StatusBadRequest {
		t.Fatal(code)
	}
}

func TestRewards_TCGdexFailureAddsNothing(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	form := url.Values{"csrf": {e.csrf(t, c)}, "card": {"base1-4"}, "name": {"Charizard"}, "rarity": {"rare"}, "price": {"300"}, "stock": {"1"}}
	form.Set("nonce", e.nonce(t, c, "/admin/rewards", form))
	e.cards.fail(errors.New("secret detail"))
	code, body, _ := e.post(c, "/admin/rewards/apply", form)
	if code != http.StatusBadRequest || !strings.Contains(body, "Nothing was added. TCGdex could not be reached") || strings.Contains(body, "secret detail") {
		t.Fatal(code, body)
	}
	for _, path := range []string{"/admin/rewards?q=char", "/admin/rewards?card=base1-4"} {
		rec := e.do(http.MethodGet, path, nil, cookie(c))
		if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "could not be reached") {
			t.Fatal(path, rec.Code)
		}
	}
	if len(e.rewardList(t)) != 0 {
		t.Fatal("half made reward")
	}
	// The same form works once TCGdex is back.
	e.cards.fail(nil)
	if code, _, loc := e.post(c, "/admin/rewards/apply", form); code != http.StatusSeeOther || !strings.Contains(loc, "done=created") {
		t.Fatal(code, loc)
	}
	rec := e.do(http.MethodGet, "/admin/rewards?card=nope-1", nil, cookie(c))
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "no such card") {
		t.Fatal(rec.Code)
	}
}

func TestRewards_StockEditAndSwitch(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	token := e.csrf(t, c)
	add := url.Values{"csrf": {token}, "card": {"base1-4"}, "name": {"Charizard"}, "rarity": {"rare"}, "price": {"300"}, "stock": {"5"}}
	add.Set("nonce", e.nonce(t, c, "/admin/rewards", add))
	e.post(c, "/admin/rewards/apply", add)

	stock := func(op, amount string) url.Values {
		return url.Values{"csrf": {token}, "id": {"1"}, "operation": {op}, "amount": {amount}}
	}
	check := func(want int64) {
		t.Helper()
		if got := e.rewardList(t)[0].Stock; got != want {
			t.Fatalf("stock %d, want %d", got, want)
		}
	}
	for _, bad := range []url.Values{stock("remove", "6"), stock("add", "0"), stock("add", "10001"), stock("set", "1")} {
		if code, _, _ := e.post(c, "/admin/rewards/stock", bad); code != http.StatusBadRequest {
			t.Error(bad, code)
		}
	}
	form := stock("remove", "4")
	form.Set("nonce", e.nonce(t, c, "/admin/rewards/stock", form))
	check(5)
	// Two are redeemed between the two steps: the amount no longer fits.
	if _, _, err := e.db.AddRewardStock(t.Context(), 1, -2, 100, 1); err != nil {
		t.Fatal(err)
	}
	if code, body, _ := e.post(c, "/admin/rewards/stock/apply", form); code != http.StatusBadRequest || !strings.Contains(body, "the stock is 3") {
		t.Fatal(code)
	}
	check(3)
	form = stock("add", "4")
	form.Set("nonce", e.nonce(t, c, "/admin/rewards/stock", form))
	if _, _, err := e.db.AddRewardStock(t.Context(), 1, -1, 100, 1); err != nil {
		t.Fatal(err)
	}
	for _, done := range []string{"saved", "duplicate"} {
		code, _, loc := e.post(c, "/admin/rewards/stock/apply", form)
		if code != http.StatusSeeOther || loc != "/admin/rewards?done="+done+"&id=1" {
			t.Fatal(code, loc)
		}
	}
	check(6) // added to what was there, not overwritten

	edit := url.Values{"csrf": {token}, "id": {"1"}, "name": {"Dark Charizard"}, "rarity": {"common"}, "price": {"100"}}
	code, body, _ := e.post(c, "/admin/rewards/edit", edit)
	if code != http.StatusOK || !strings.Contains(body, "Dark Charizard") || e.rewardList(t)[0].Price != 300 {
		t.Fatal(code)
	}
	if code, _, _ := e.post(c, "/admin/rewards/edit/apply", edit); code != http.StatusSeeOther {
		t.Fatal(code)
	}
	if code, body, _ := e.post(c, "/admin/rewards/edit", edit); code != http.StatusOK || !strings.Contains(body, "Nothing to change") {
		t.Fatal(code)
	}
	edit.Set("price", "-1")
	if code, _, _ := e.post(c, "/admin/rewards/edit/apply", edit); code != http.StatusBadRequest {
		t.Fatal(code)
	}

	for _, to := range []string{"on", "off"} {
		sw := url.Values{"csrf": {token}, "id": {"1"}, "to": {to}}
		if code, _, _ := e.post(c, "/admin/rewards/switch", sw); code != http.StatusOK || e.rewardList(t)[0].Enabled == (to == "on") {
			t.Fatal("review switched", code)
		}
		if code, _, _ := e.post(c, "/admin/rewards/switch/apply", sw); code != http.StatusSeeOther || e.rewardList(t)[0].Enabled != (to == "on") {
			t.Fatal(to, code)
		}
	}
	got := e.rewardList(t)[0]
	if got.Name != "Dark Charizard" || got.Rarity != "common" || got.Price != 100 || got.Stock != 6 {
		t.Fatalf("%+v", got)
	}

	// Writes need the CSRF token and an existing reward.
	for _, path := range []string{"", "/apply", "/edit", "/edit/apply", "/stock", "/stock/apply", "/switch", "/switch/apply"} {
		if code, _, _ := e.post(c, "/admin/rewards"+path, url.Values{"id": {"1"}}); code != http.StatusForbidden {
			t.Error(path, code)
		}
	}
	for _, id := range []string{"9", "x"} {
		if code, _, _ := e.post(c, "/admin/rewards/stock", url.Values{"csrf": {token}, "id": {id}}); code != http.StatusNotFound {
			t.Error(id, code)
		}
		if rec := e.do(http.MethodGet, "/admin/rewards?id="+id, nil, cookie(c)); rec.Code != http.StatusNotFound {
			t.Error(id, rec.Code)
		}
	}
}

func TestRewards_OrdersShowTheUserMasked(t *testing.T) {
	e := newEnv(t)
	c := e.login(t)
	if err := e.db.CreateUser(t.Context(), db.NewUser{ID: "u1", Email: "alice@example.com", DisplayName: "Alice", CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if _, err := e.db.InsertReward(t.Context(), db.Reward{CardID: "c" + strconv.Itoa(i), CardImage: "x", ImageFile: "f" + strconv.Itoa(i), Name: "Card " + strconv.Itoa(i), Rarity: "rare", Price: 1, CreatedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		"INSERT INTO reward_orders (id, user_id, checkout_id, total, balance_after, created_at) VALUES (7, 'u1', 'k', 800, 0, 1)",
		"INSERT INTO reward_order_items (order_id, user_id, reward_id, price) VALUES (7, 'u1', 1, 300), (7, 'u1', 2, 500)",
	} {
		if _, err := e.db.Write.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	body := e.get(t, c, "/admin/rewards")
	mustContain(t, body, "#7", "a***@example.com", "Card 0</a> (300), ", "Card 1</a> (500)", "<td>800</td>")
	if strings.Contains(body, "alice@") {
		t.Error("email shown")
	}
}
