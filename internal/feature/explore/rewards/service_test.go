package rewards

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/rewards/tcgdex"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/credit"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/images"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/flags"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/auth"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// fakeCards is TCGdex: every card "s-<n>" exists.
type fakeCards struct {
	mu        sync.Mutex
	art       []byte
	cardErr   error
	imageErr  error
	downloads []string
}

func (f *fakeCards) Search(context.Context, string, int, int) ([]tcgdex.CardSummary, error) {
	return []tcgdex.CardSummary{{ID: "s-1", Name: "One", Image: "https://assets.tcgdex.net/en/s/s/1"}}, f.cardErr
}

func (f *fakeCards) Card(_ context.Context, id string) (tcgdex.Card, error) {
	c := tcgdex.Card{CardSummary: tcgdex.CardSummary{ID: id, Name: "Card " + id, Image: "https://assets.tcgdex.net/en/s/s/" + id}, Rarity: "Ultra Rare"}
	c.Set.Name = "Set"
	if id == "s-noimage" {
		c.Image = ""
	}
	return c, f.cardErr
}

func (f *fakeCards) Image(_ context.Context, base string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.downloads = append(f.downloads, base)
	return f.art, f.imageErr
}

type discount int

func (d discount) RewardDiscountPercent(context.Context, string) (int, error) { return int(d), nil }

func (d discount) RewardDiscountPercentTx(context.Context, *sql.Tx, string) (int, error) {
	return int(d), nil
}

type testEnv struct {
	db    *db.DB
	svc   *Service
	cards *fakeCards
	files images.Store
	dir   string
}

func newEnv(t *testing.T, users ...string) *testEnv {
	t.Helper()
	d, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, id := range users {
		if err := d.CreateUser(t.Context(), db.NewUser{ID: id, Email: id + "@example.com", DisplayName: id, CreatedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	var art bytes.Buffer
	if err := png.Encode(&art, image.NewNRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	e := &testEnv{db: d, cards: &fakeCards{art: art.Bytes()}, files: images.Store{Dir: dir}, dir: dir}
	log := slog.New(slog.DiscardHandler)
	e.svc = NewService(d, credit.NewService(d, 20, clock.RealClock{}, log), events.NewService(d, clock.RealClock{}), NoEntitlements{}, e.cards, e.files, "https://x.test/images/", clock.RealClock{}, log)
	return e
}

func (e *testEnv) add(t *testing.T, card string, price, stock int64, on bool) int64 {
	t.Helper()
	id, err := e.svc.Create(t.Context(), card, Details{Name: "Card " + card, Rarity: Rare, Price: price}, stock)
	if err != nil {
		t.Fatal(err)
	}
	if on {
		if err := e.svc.SetEnabled(t.Context(), id, true); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func (e *testEnv) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := e.db.Write.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

// own gives userID the reward, as a checkout (B33) will.
func (e *testEnv) own(t *testing.T, userID string, reward int64) {
	t.Helper()
	e.exec(t, "INSERT INTO reward_orders (id, user_id, checkout_id, total, balance_after, created_at) VALUES (?, ?, ?, 0, 0, 1)", reward, userID, reward)
	e.exec(t, "INSERT INTO reward_order_items (order_id, user_id, reward_id, price) VALUES (?, ?, ?, 0)", reward, userID, reward)
}

func (e *testEnv) cardFiles(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(e.dir, "cards"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	var names []string
	for _, f := range entries {
		names = append(names, f.Name())
	}
	return names
}

func TestRarityOf_EveryTCGdexRarityIsMapped(t *testing.T) {
	raw, err := os.ReadFile("tcgdex/testdata/rarities.json")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	if err := json.Unmarshal(raw, &names); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if _, ok := tcgdexRarities[strings.ToLower(n)]; !ok {
			t.Error("not mapped:", n)
		}
	}
	for name, want := range map[string]string{
		"Common": Common, "Uncommon": Common, "None": Common, "": Common, "Rare": Rare, " Holo Rare ": Rare,
		"Ultra Rare": UltraRare, "Secret Rare": UltraRare, "A new rare": Rare, "Something": Common,
	} {
		if got := RarityOf(name); got != want {
			t.Errorf("%q = %s, want %s", name, got, want)
		}
	}
}

func TestList_ShowsSwitchedOnRewardsWithWhatTheUserHas(t *testing.T) {
	e := newEnv(t, "u1", "u2")
	sold := e.add(t, "s-1", 333, 0, true)
	inCart := e.add(t, "s-2", 500, 3, true)
	off := e.add(t, "s-3", 100, 1, false)
	e.own(t, "u1", sold)
	e.own(t, "u1", off)
	e.exec(t, "INSERT INTO cart_items (user_id, reward_id, added_at) VALUES ('u1', ?, 1)", inCart)

	e.svc.plans = discount(5)
	list, err := e.svc.List(t.Context(), "u1")
	if err != nil {
		t.Fatal(err)
	}
	if list.DiscountPercent != 5 || list.CreditBalance != 20 || len(list.Items) != 2 {
		t.Fatalf("%+v", list)
	}
	first, second := list.Items[0], list.Items[1]
	if first.ID != inCart || !first.InCart || first.Owned || first.Price != 500 || first.FinalPrice != 475 || first.Stock != 3 || !first.Available {
		t.Fatalf("%+v", first)
	}
	// Sold out stays listed; 333 * 95 / 100 is rounded down.
	if second.ID != sold || !second.Owned || second.InCart || second.Stock != 0 || second.FinalPrice != 316 {
		t.Fatalf("%+v", second)
	}
	other, err := e.svc.List(t.Context(), "u2")
	if err != nil || other.Items[0].InCart || other.Items[1].Owned {
		t.Fatal(other, err)
	}

	// A switched off reward stays in the collection: it is still read for its owner.
	rows, err := e.db.RewardsForUser(t.Context(), "u1")
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(rows, func(r db.UserReward) bool { return r.ID == off })
	if i < 0 || !rows[i].Owned || e.svc.Item(rows[i], 0).Available {
		t.Fatalf("%+v", rows)
	}
}

func TestCreate_NothingIsLeftWhenItFails(t *testing.T) {
	e := newEnv(t)
	d := Details{Name: "N", Rarity: Common, Price: 100}
	boom := errors.New("tcgdex is down")
	for name, set := range map[string]func(){
		"card":  func() { e.cards.cardErr, e.cards.imageErr = boom, nil },
		"image": func() { e.cards.cardErr, e.cards.imageErr = nil, boom },
	} {
		set()
		if _, err := e.svc.Create(t.Context(), "s-1", d, 1); !errors.Is(err, boom) {
			t.Fatal(name, err)
		}
	}
	e.cards.cardErr, e.cards.imageErr = nil, nil
	// The database refuses the row after the file was written.
	e.exec(t, "CREATE TRIGGER no_rewards BEFORE INSERT ON rewards BEGIN SELECT RAISE(ABORT, 'no'); END")
	if _, err := e.svc.Create(t.Context(), "s-1", d, 1); err == nil {
		t.Fatal("inserted")
	}
	list, err := e.svc.Rewards(t.Context(), 0, 10)
	if err != nil || len(list) != 0 || len(e.cardFiles(t)) != 0 {
		t.Fatal(list, e.cardFiles(t), err)
	}
}

func TestCreate_ChecksValuesAndOneRewardPerCard(t *testing.T) {
	e := newEnv(t)
	ok := Details{Name: "N", Rarity: Common, Price: 100}
	for _, bad := range []Details{
		{Name: "", Rarity: Common, Price: 1}, {Name: " x", Rarity: Common, Price: 1}, {Name: strings.Repeat("é", 81), Rarity: Common, Price: 1},
		{Name: "x", Rarity: "epic", Price: 1}, {Name: "x", Rarity: Common, Price: 0}, {Name: "x", Rarity: Common, Price: MaxPrice + 1},
	} {
		if _, err := e.svc.Create(t.Context(), "s-1", bad, 1); !errors.Is(err, ErrInvalid) {
			t.Error(bad, err)
		}
	}
	for _, stock := range []int64{-1, MaxStock + 1} {
		if _, err := e.svc.Create(t.Context(), "s-1", ok, stock); !errors.Is(err, ErrInvalid) {
			t.Error(stock, err)
		}
	}
	id, err := e.svc.Create(t.Context(), "s-1", ok, 0)
	if err != nil {
		t.Fatal(err)
	}
	r, err := e.svc.Reward(t.Context(), id)
	if err != nil || r.Enabled || r.CardImage != "https://assets.tcgdex.net/en/s/s/s-1" || r.CardSet != "Set" {
		t.Fatalf("%+v %v", r, err)
	}
	files := e.cardFiles(t)
	if len(files) != 1 || files[0] != r.ImageFile || e.svc.ImageURL(r.Reward) != "https://x.test/images/cards/"+r.ImageFile {
		t.Fatal(files, r.ImageFile)
	}
	if _, err := e.svc.Create(t.Context(), "s-1", ok, 1); !errors.Is(err, ErrExists) {
		t.Fatal(err)
	}
	draft, err := e.svc.Draft(t.Context(), "s-1")
	if err != nil || draft.RewardID != id || draft.Rarity != UltraRare || draft.Price != 500 {
		t.Fatalf("%+v %v", draft, err)
	}
	if _, err := e.svc.Draft(t.Context(), "s-noimage"); !errors.Is(err, tcgdex.ErrNoImage) {
		t.Fatal(err)
	}
	found, more, err := e.svc.Search(t.Context(), " one ", 1)
	if err != nil || more || len(found) != 1 || found[0].RewardID != id {
		t.Fatal(found, more, err)
	}
	if _, _, err := e.svc.Search(t.Context(), "  ", 1); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	e.svc.files = nil
	if _, err := e.svc.Create(t.Context(), "s-2", ok, 1); !errors.Is(err, ErrNoImages) || e.svc.Ready() {
		t.Fatal(err)
	}
}

func TestAddStock_NeverBelowZero(t *testing.T) {
	e := newEnv(t)
	id := e.add(t, "s-1", 100, 10, true)
	// 30 removals of 1 at once while only 10 are there.
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, refused := 0, 0
	for range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.svc.AddStock(context.Background(), id, -1)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				ok++
			case errors.Is(err, ErrStock):
				refused++
			}
		}()
	}
	wg.Wait()
	r, err := e.svc.Reward(t.Context(), id)
	if err != nil || ok != 10 || refused != 20 || r.Stock != 0 {
		t.Fatal(ok, refused, r.Stock, err)
	}
	if n, err := e.svc.AddStock(t.Context(), id, 7); err != nil || n != 7 {
		t.Fatal(n, err)
	}
	if _, err := e.svc.AddStock(t.Context(), id, -8); !errors.Is(err, ErrStock) {
		t.Fatal(err)
	}
	for _, bad := range []int64{0, MaxStockChange + 1, -MaxStockChange - 1} {
		if _, err := e.svc.AddStock(t.Context(), id, bad); !errors.Is(err, ErrInvalid) {
			t.Error(bad, err)
		}
	}
	e.exec(t, "UPDATE rewards SET stock = ?", MaxStock)
	if _, err := e.svc.AddStock(t.Context(), id, 1); !errors.Is(err, ErrStock) {
		t.Fatal(err)
	}
	for _, err := range []error{
		func() error { _, err := e.svc.AddStock(t.Context(), 99, 1); return err }(),
		e.svc.SetEnabled(t.Context(), 99, true),
		e.svc.Update(t.Context(), 99, Details{Name: "x", Rarity: Common, Price: 1}),
		func() error { _, err := e.svc.Reward(t.Context(), 99); return err }(),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Error(err)
		}
	}
	if err := e.svc.Update(t.Context(), id, Details{Name: "x", Rarity: Common, Price: 0}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestRestore_DownloadsMissingImagesUnderTheSameName(t *testing.T) {
	e := newEnv(t, "u1")
	on := e.add(t, "s-1", 100, 1, true)
	e.add(t, "s-2", 100, 1, false)
	before := e.cardFiles(t)
	for _, f := range before {
		if err := e.files.RemoveCard(f); err != nil {
			t.Fatal(err)
		}
	}
	list, err := e.svc.List(t.Context(), "u1")
	if err != nil || list.Items[0].ID != on || list.Items[0].ImageURL != "https://x.test/images/placeholder.png" {
		t.Fatal(list, err)
	}
	e.cards.imageErr = errors.New("down")
	if restored, failed, err := e.svc.Restore(t.Context()); err != nil || restored != 0 || failed != 2 {
		t.Fatal(restored, failed, err)
	}
	e.cards.imageErr = nil
	e.cards.downloads = nil
	if restored, failed, err := e.svc.Restore(t.Context()); err != nil || restored != 2 || failed != 0 {
		t.Fatal(restored, failed, err)
	}
	if !slices.Equal(e.cardFiles(t), before) || e.cards.downloads[0] != "https://assets.tcgdex.net/en/s/s/s-1" {
		t.Fatal(e.cardFiles(t), e.cards.downloads)
	}
	if restored, _, err := e.svc.Restore(t.Context()); err != nil || restored != 0 {
		t.Fatal(restored, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	(&ImageJob{Service: e.svc, Interval: time.Hour, Log: slog.New(slog.DiscardHandler)}).Run(ctx)
}

type tokenIsUser struct{}

func (tokenIsUser) Authenticate(_ context.Context, token string) (auth.Principal, error) {
	if token == "" {
		return auth.Principal{}, auth.ErrUnauthorized
	}
	return auth.Principal{UserID: token}, nil
}

type flagState bool

func (f flagState) Enabled(_ context.Context, key string, s flags.Subject) bool {
	return bool(f) && key == flags.Rewards && s.UserID != ""
}

func (e *testEnv) get(on bool, user string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	NewHandler(e.svc, tokenIsUser{}, flagState(on), slog.New(slog.DiscardHandler)).Register(mux)
	req := httptest.NewRequest(http.MethodGet, "/v1/rewards", nil)
	if user != "" {
		req.Header.Set("Authorization", "Bearer "+user)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// The field names are the contract of api.md §18.
func TestHandler_RewardsJSON(t *testing.T) {
	e := newEnv(t, "u1")
	rec := e.get(true, "u1")
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != 200 || got != `{"items":[],"discountPercent":0,"creditBalance":20}` {
		t.Fatal(rec.Code, got)
	}
	id := e.add(t, "s-1", 500, 3, true)
	r, err := e.svc.Reward(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	rec = e.get(true, "u1")
	want := `{"items":[{"id":1,"name":"Card s-1","rarity":"rare","imageUrl":"https://x.test/images/cards/` + r.ImageFile +
		`","price":500,"finalPrice":500,"stock":3,"available":true,"owned":false,"inCart":false}],"discountPercent":0,"creditBalance":20}`
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != 200 || got != want || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(rec.Code, got)
	}
	for _, tc := range []struct {
		on     bool
		user   string
		status int
		code   string
	}{
		{true, "", 401, "unauthorized"},
		{false, "u1", 403, "feature_disabled"},
		{true, "gone", 401, "unauthorized"}, // account deleted while the token is valid
	} {
		rec := e.get(tc.on, tc.user)
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.code) {
			t.Error(tc, rec.Code, rec.Body)
		}
	}
}
