package rewards_test

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

func TestRewards_SearchAndAddOnce(t *testing.T) {
	e := server.NewEnv(t)
	if err := e.Images.EnsurePlaceholder(); err != nil {
		t.Fatal(err)
	}
	c := e.Login(t)
	server.MustContain(t, e.Get(t, c, "/admin/operations/rewards"), `href="/admin/operations/rewards" class="active"`, "No rewards yet.", "Nothing was redeemed yet.", "Search cards")
	// Only the pages that show TCGdex cards may load images from TCGdex.
	for path, want := range map[string]string{
		"/admin/operations/rewards": server.OwnImages, "/admin/operations/rewards?q=char": server.TCGdexImages, "/admin/operations/rewards?card=base1-4": server.TCGdexImages,
	} {
		if got := e.CSP(t, c, path); !strings.HasSuffix(got, want) {
			t.Error(path, got)
		}
	}
	if got := e.CSP(t, c, "/admin/monitor/overview"); strings.Contains(got, "tcgdex") {
		t.Error(got)
	}
	body := e.Get(t, c, "/admin/operations/rewards?q=char&page=2")
	server.MustContain(t, body, `src="https://assets.tcgdex.net/en/base/base1/4/low.webp"`, "Charizard &lt;b&gt;", "card=base1-4", "Previous cards")
	if e.Cards.Page() != 2 || strings.Contains(body, "More cards") {
		t.Error("paging")
	}
	server.MustContain(t, e.Get(t, c, "/admin/operations/rewards?q=nothing"), "No card with an image")
	server.MustContain(t, e.Get(t, c, "/admin/operations/rewards?card=base1-4"), "New reward: Charizard", "TCGdex rarity “Rare”", `<option value="rare" selected>`, `value="300"`, "set Base Set")

	form := url.Values{"csrf": {e.CSRF(t, c)}, "card": {"base1-4"}, "name": {" Charizard "}, "rarity": {"ultra_rare"}, "price": {"500"}, "stock": {"x"}}
	if code, body, _ := e.Post(c, "/admin/operations/rewards", form); code != http.StatusBadRequest || !strings.Contains(body, "Stock must be") {
		t.Fatal(code)
	}
	form.Set("stock", "3")
	form.Set("price", "0")
	if code, body, _ := e.Post(c, "/admin/operations/rewards", form); code != http.StatusBadRequest || !strings.Contains(body, "price from 1") {
		t.Fatal(code)
	}
	form.Set("price", "500")
	form.Set("nonce", e.Nonce(t, c, "/admin/operations/rewards", form))
	if len(e.RewardList(t)) != 0 {
		t.Fatal("review added a reward")
	}
	for i, done := range []string{"created", "duplicate"} {
		code, _, loc := e.Post(c, "/admin/operations/rewards/apply", form)
		if code != http.StatusSeeOther || loc != "/admin/operations/rewards?done="+done+"&id=1" {
			t.Fatalf("apply %d: %d %q", i, code, loc)
		}
	}
	list := e.RewardList(t)
	if len(list) != 1 || list[0].Enabled || list[0].Name != "Charizard" || list[0].Rarity != "ultra_rare" || list[0].Stock != 3 || list[0].Price != 500 {
		t.Fatalf("%+v", list)
	}
	server.MustContain(t, e.Get(t, c, "/admin/operations/rewards?id=1&done=created"), "Added, switched off", server.BaseURL+"/images/cards/"+list[0].ImageFile, "3 in stock")
	server.MustContain(t, e.Get(t, c, "/admin/operations/rewards"), server.BaseURL+"/images/cards/"+list[0].ImageFile, "Base Set · base1-4")
	server.MustContain(t, e.Get(t, c, "/admin/operations/rewards?q=char"), "Reward #1")
	// The same card again, with a new form.
	form.Set("nonce", strings.Repeat("a", 32))
	if code, body, _ := e.Post(c, "/admin/operations/rewards/apply", form); code != http.StatusBadRequest || !strings.Contains(body, "already is a reward") {
		t.Fatal(code)
	}
	form.Set("nonce", "x")
	if code, _, _ := e.Post(c, "/admin/operations/rewards/apply", form); code != http.StatusBadRequest {
		t.Fatal(code)
	}
}

func TestRewards_TCGdexFailureAddsNothing(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	form := url.Values{"csrf": {e.CSRF(t, c)}, "card": {"base1-4"}, "name": {"Charizard"}, "rarity": {"rare"}, "price": {"300"}, "stock": {"1"}}
	form.Set("nonce", e.Nonce(t, c, "/admin/operations/rewards", form))
	e.Cards.Fail(errors.New("secret detail"))
	code, body, _ := e.Post(c, "/admin/operations/rewards/apply", form)
	if code != http.StatusBadRequest || !strings.Contains(body, "Nothing was added. TCGdex could not be reached") || strings.Contains(body, "secret detail") {
		t.Fatal(code, body)
	}
	for _, path := range []string{"/admin/operations/rewards?q=char", "/admin/operations/rewards?card=base1-4"} {
		rec := e.Do(http.MethodGet, path, nil, server.Cookie(c))
		if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "could not be reached") {
			t.Fatal(path, rec.Code)
		}
	}
	if len(e.RewardList(t)) != 0 {
		t.Fatal("half made reward")
	}
	// The same form works once TCGdex is back.
	e.Cards.Fail(nil)
	if code, _, loc := e.Post(c, "/admin/operations/rewards/apply", form); code != http.StatusSeeOther || !strings.Contains(loc, "done=created") {
		t.Fatal(code, loc)
	}
	rec := e.Do(http.MethodGet, "/admin/operations/rewards?card=nope-1", nil, server.Cookie(c))
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "no such card") {
		t.Fatal(rec.Code)
	}
}

func TestRewards_StockEditAndSwitch(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	token := e.CSRF(t, c)
	add := url.Values{"csrf": {token}, "card": {"base1-4"}, "name": {"Charizard"}, "rarity": {"rare"}, "price": {"300"}, "stock": {"5"}}
	add.Set("nonce", e.Nonce(t, c, "/admin/operations/rewards", add))
	e.Post(c, "/admin/operations/rewards/apply", add)

	stock := func(op, amount string) url.Values {
		return url.Values{"csrf": {token}, "id": {"1"}, "operation": {op}, "amount": {amount}}
	}
	check := func(want int64) {
		t.Helper()
		if got := e.RewardList(t)[0].Stock; got != want {
			t.Fatalf("stock %d, want %d", got, want)
		}
	}
	for _, bad := range []url.Values{stock("remove", "6"), stock("add", "0"), stock("add", "10001"), stock("set", "1")} {
		if code, _, _ := e.Post(c, "/admin/operations/rewards/stock", bad); code != http.StatusBadRequest {
			t.Error(bad, code)
		}
	}
	form := stock("remove", "4")
	form.Set("nonce", e.Nonce(t, c, "/admin/operations/rewards/stock", form))
	check(5)
	// Two are redeemed between the two steps: the amount no longer fits.
	if _, _, err := e.DB.AddRewardStock(t.Context(), 1, -2, 100, 1); err != nil {
		t.Fatal(err)
	}
	if code, body, _ := e.Post(c, "/admin/operations/rewards/stock/apply", form); code != http.StatusBadRequest || !strings.Contains(body, "the stock is 3") {
		t.Fatal(code)
	}
	check(3)
	form = stock("add", "4")
	form.Set("nonce", e.Nonce(t, c, "/admin/operations/rewards/stock", form))
	if _, _, err := e.DB.AddRewardStock(t.Context(), 1, -1, 100, 1); err != nil {
		t.Fatal(err)
	}
	for _, done := range []string{"saved", "duplicate"} {
		code, _, loc := e.Post(c, "/admin/operations/rewards/stock/apply", form)
		if code != http.StatusSeeOther || loc != "/admin/operations/rewards?done="+done+"&id=1" {
			t.Fatal(code, loc)
		}
	}
	check(6) // added to what was there, not overwritten

	edit := url.Values{"csrf": {token}, "id": {"1"}, "name": {"Dark Charizard"}, "rarity": {"common"}, "price": {"100"}}
	code, body, _ := e.Post(c, "/admin/operations/rewards/edit", edit)
	if code != http.StatusOK || !strings.Contains(body, "Dark Charizard") || e.RewardList(t)[0].Price != 300 {
		t.Fatal(code)
	}
	if code, _, _ := e.Post(c, "/admin/operations/rewards/edit/apply", edit); code != http.StatusSeeOther {
		t.Fatal(code)
	}
	if code, body, _ := e.Post(c, "/admin/operations/rewards/edit", edit); code != http.StatusOK || !strings.Contains(body, "Nothing to change") {
		t.Fatal(code)
	}
	edit.Set("price", "-1")
	if code, _, _ := e.Post(c, "/admin/operations/rewards/edit/apply", edit); code != http.StatusBadRequest {
		t.Fatal(code)
	}

	for _, to := range []string{"on", "off"} {
		sw := url.Values{"csrf": {token}, "id": {"1"}, "to": {to}}
		if code, _, _ := e.Post(c, "/admin/operations/rewards/switch", sw); code != http.StatusOK || e.RewardList(t)[0].Enabled == (to == "on") {
			t.Fatal("review switched", code)
		}
		if code, _, _ := e.Post(c, "/admin/operations/rewards/switch/apply", sw); code != http.StatusSeeOther || e.RewardList(t)[0].Enabled != (to == "on") {
			t.Fatal(to, code)
		}
	}
	got := e.RewardList(t)[0]
	if got.Name != "Dark Charizard" || got.Rarity != "common" || got.Price != 100 || got.Stock != 6 {
		t.Fatalf("%+v", got)
	}

	// Writes need the CSRF token and an existing reward.
	for _, path := range []string{"", "/apply", "/edit", "/edit/apply", "/stock", "/stock/apply", "/switch", "/switch/apply"} {
		if code, _, _ := e.Post(c, "/admin/operations/rewards"+path, url.Values{"id": {"1"}}); code != http.StatusForbidden {
			t.Error(path, code)
		}
	}
	for _, id := range []string{"9", "x"} {
		if code, _, _ := e.Post(c, "/admin/operations/rewards/stock", url.Values{"csrf": {token}, "id": {id}}); code != http.StatusNotFound {
			t.Error(id, code)
		}
		if rec := e.Do(http.MethodGet, "/admin/operations/rewards?id="+id, nil, server.Cookie(c)); rec.Code != http.StatusNotFound {
			t.Error(id, rec.Code)
		}
	}
}

func TestRewards_OrdersShowTheUserMasked(t *testing.T) {
	e := server.NewEnv(t)
	c := e.Login(t)
	if err := e.DB.CreateUser(t.Context(), db.NewUser{ID: "u1", Email: "alice@example.com", DisplayName: "Alice", CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if _, err := e.DB.InsertReward(t.Context(), db.Reward{CardID: "c" + strconv.Itoa(i), CardImage: "x", ImageFile: "f" + strconv.Itoa(i), Name: "Card " + strconv.Itoa(i), Rarity: "rare", Price: 1, CreatedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		"INSERT INTO reward_orders (id, user_id, checkout_id, total, balance_after, created_at) VALUES (7, 'u1', 'k', 800, 0, 1)",
		"INSERT INTO reward_order_items (order_id, user_id, reward_id, price) VALUES (7, 'u1', 1, 300), (7, 'u1', 2, 500)",
	} {
		if _, err := e.DB.Write.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	body := e.Get(t, c, "/admin/operations/rewards")
	server.MustContain(t, body, "#7", "a***@example.com", "Card 0</a> (300), ", "Card 1</a> (500)", "<td>800</td>")
	if strings.Contains(body, "alice@") {
		t.Error("email shown")
	}
}
