package chatbot

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// fakeStore serves testdata: the whole PokeAPI catalog (names and types) and
// the details of a few Pokémon; the rest is "not cached yet".
type fakeStore struct {
	mu    sync.Mutex
	sig   db.ChatbotSignature
	rows  []db.ChatbotPokemon
	err   error
	loads atomic.Int64
}

func (s *fakeStore) ChatbotSignature(context.Context) (db.ChatbotSignature, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sig, s.err
}

func (s *fakeStore) ChatbotCatalog(context.Context) ([]db.ChatbotPokemon, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loads.Add(1)
	return slices.Clone(s.rows), s.err
}

var testRows = sync.OnceValue(func() []db.ChatbotPokemon {
	lines := func(path string) []string {
		b, err := os.ReadFile(path)
		if err != nil {
			panic(err)
		}
		var out []string
		sc := bufio.NewScanner(bytes.NewReader(b))
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			out = append(out, sc.Text())
		}
		return out
	}
	details := map[int64]string{}
	for _, l := range lines("testdata/details.jsonl") {
		var d struct {
			ID int64 `json:"id"`
		}
		if err := json.Unmarshal([]byte(l), &d); err != nil {
			panic(err)
		}
		details[d.ID] = l
	}
	var rows []db.ChatbotPokemon
	for _, l := range lines("testdata/catalog.tsv") {
		f := strings.Split(l, "\t")
		id, err := strconv.ParseInt(f[0], 10, 64)
		if err != nil {
			panic(err)
		}
		r := db.ChatbotPokemon{Payload: details[id]}
		r.ID, r.Name, r.Types, r.ImageStatus = id, f[1], f[2], "cached"
		rows = append(rows, r)
	}
	return rows
})

type testClock struct{ millis atomic.Int64 }

func (c *testClock) Now() time.Time          { return time.UnixMilli(c.millis.Load()) }
func (c *testClock) advance(d time.Duration) { c.millis.Add(d.Milliseconds()) }

// cycle returns 0, 1, 2, ... modulo n, so tests are deterministic and still
// reach every wording.
type cycle struct{ n atomic.Int64 }

func (c *cycle) IntN(n int) int { return int((c.n.Add(1) - 1) % int64(n)) }

type first struct{}

func (first) IntN(int) int { return 0 }

func newTestEngine(t testing.TB, rnd Rand) (*Engine, *fakeStore, *testClock) {
	t.Helper()
	store := &fakeStore{rows: testRows()}
	clk := &testClock{}
	e, err := NewEngine(store, clk, "https://img.test/images/", rnd, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return e, store, clk
}

func favouritesOf(ids ...int64) func(context.Context) ([]int64, error) {
	return func(context.Context) ([]int64, error) { return ids, nil }
}

func ask(t testing.TB, e *Engine, text, chatbotCtx string) Reply {
	t.Helper()
	r, err := e.Answer(context.Background(), Query{Text: text, Context: chatbotCtx, Favourites: favouritesOf(25, 6)})
	if err != nil {
		t.Fatalf("Answer(%q): %v", text, err)
	}
	return r
}

// checkShape verifies what every reply guarantees.
func checkShape(t testing.TB, text string, r Reply) {
	t.Helper()
	if r.Intent == "" || len(r.Bubbles) == 0 || r.Bubbles[0].Type != BubbleText || r.Suggestions == nil || r.Actions == nil {
		t.Fatalf("%q: incomplete reply %+v", text, r)
	}
	if len(r.Context) > maxContextLen {
		t.Fatalf("%q: context of %d chars", text, len(r.Context))
	}
	for _, b := range r.Bubbles {
		filled := b.Text
		if b.Type != BubbleText {
			filled = b.FallbackText
		}
		if filled == "" || strings.ContainsAny(filled, "{}") {
			t.Fatalf("%q: bubble %s reads %q", text, b.Type, filled)
		}
	}
	for _, s := range r.Suggestions {
		if s == "" || strings.ContainsAny(s, "{}") {
			t.Fatalf("%q: suggestion %q", text, s)
		}
	}
}

// checkSuggestions sends every suggestion back: each must match an intent.
func checkSuggestions(t testing.TB, e *Engine, text string, r Reply) {
	t.Helper()
	for _, s := range r.Suggestions {
		got := ask(t, e, s, r.Context)
		if got.Intent == IntentNotUnderstood || got.Intent == IntentOutOfScope {
			t.Errorf("%q suggests %q, which is %s", text, s, got.Intent)
		}
		// Without the context too: a suggestion may be tapped later.
		got = ask(t, e, s, "")
		if got.Intent == IntentNotUnderstood || got.Intent == IntentOutOfScope {
			t.Errorf("%q suggests %q, which is %s without context", text, s, got.Intent)
		}
	}
}

func TestRules_EveryExampleMatchesItsIntent(t *testing.T) {
	e, _, _ := newTestEngine(t, &cycle{})
	for _, rule := range e.Rules() {
		if len(rule.Examples) == 0 {
			t.Errorf("%s has no example", rule.Intent)
		}
		for _, text := range rule.Examples {
			r := ask(t, e, text, "")
			checkShape(t, text, r)
			if r.Intent != rule.Intent {
				t.Errorf("%q: intent %s, want %s (%+v)", text, r.Intent, rule.Intent, r.Match)
				continue
			}
			// The bubbles are the ones the rule declares (all data is there).
			var got []string
			for _, b := range r.Bubbles {
				got = append(got, b.Type)
			}
			if !slices.Equal(got, rule.Bubbles) {
				t.Errorf("%q: bubbles %v, want %v", text, got, rule.Bubbles)
			}
			if r.Chargeable == rule.Free {
				t.Errorf("%q: chargeable %v, free %v", text, r.Chargeable, rule.Free)
			}
			checkSuggestions(t, e, text, r)
		}
	}
}

func TestRules_NegativeExamples(t *testing.T) {
	e, _, _ := newTestEngine(t, &cycle{})
	for _, n := range e.rules.file.NegativeExamples {
		r := ask(t, e, n.Text, "")
		checkShape(t, n.Text, r)
		if r.Intent != n.Expect || r.Chargeable {
			t.Errorf("%q: intent %s (chargeable %v), want %s (%+v)", n.Text, r.Intent, r.Chargeable, n.Expect, r.Match)
		}
		checkSuggestions(t, e, n.Text, r)
	}
}

func TestRules_ConversationExamples(t *testing.T) {
	e, _, _ := newTestEngine(t, &cycle{})
	for _, c := range e.rules.file.ConversationsTests {
		chatbotCtx := ""
		for _, turn := range c.Turns {
			r := ask(t, e, turn.Text, chatbotCtx)
			checkShape(t, turn.Text, r)
			if r.Intent != turn.Expect {
				t.Fatalf("%q: intent %s, want %s (%+v)", turn.Text, r.Intent, turn.Expect, r.Match)
			}
			if turn.Pokemon != "" && !slices.Contains(r.Match.Pokemon, turn.Pokemon) {
				t.Fatalf("%q: about %v, want %s", turn.Text, r.Match.Pokemon, turn.Pokemon)
			}
			chatbotCtx = r.Context
		}
	}
}

func TestAnswer_Questions(t *testing.T) {
	e, _, _ := newTestEngine(t, first{})
	cases := []struct {
		text, intent, pokemon, typ, stat, superlative string
	}{
		{text: "PIKACHU HỆ GÌ?!", intent: intentTypeOf, pokemon: "pikachu"},
		{text: "pikachu he gi", intent: intentTypeOf, pokemon: "pikachu"},
		{text: "Pikachu hệ là gì", intent: intentTypeOf, pokemon: "pikachu"},
		{text: "pikachu he la gi", intent: intentTypeOf, pokemon: "pikachu"},
		{text: "Pikachu có phải hệ lá không", intent: intentTypeCheck, pokemon: "pikachu", typ: "grass"},
		{text: "bulbasaur co phai he co khong", intent: intentTypeCheck, pokemon: "bulbasaur", typ: "grass"},
		{text: "charizard fire type?", intent: intentTypeCheck, pokemon: "charizard", typ: "fire"},
		{text: "pikachu co phai he ko", intent: intentInfo, pokemon: "pikachu"},
		{text: "tốc độ của Pikachu bn", intent: intentStat, pokemon: "pikachu", stat: "speed"},
		{text: "pikachu ss raichu", intent: intentCompare, pokemon: "pikachu,raichu"},
		{text: "tấn công đặc biệt cao nhất", intent: intentTop, superlative: "special-attack"},
		{text: "con nào khoẻ nhất", intent: intentTop, superlative: "total"},
		{text: "con nao nhe nhat he nuoc", intent: intentTop, superlative: "-weight", typ: "water"},
		{text: "pokemon hệ siêu linh", intent: intentListType, typ: "psychic"},
		{text: "Pokémon loại bóng tối", intent: intentListType, typ: "dark"},
		{text: "con số 6", intent: intentInfo, pokemon: "charizard"},
		{text: "pikahcu", intent: intentInfo, pokemon: "pikachu"},
		{text: "chỉ số charizrad", intent: intentStats, pokemon: "charizard"},
		{text: "kỹ năng của bulbasuar", intent: intentAbilities, pokemon: "bulbasaur"},
		{text: "Pikáchu", intent: intentInfo, pokemon: "pikachu"},
		{text: "đá", intent: IntentOutOfScope},
		{text: "", intent: IntentOutOfScope},
		{text: "?!... 😀", intent: IntentOutOfScope},
		{text: "pokedex", intent: IntentNotUnderstood},
		{text: "tốc độ", intent: IntentAskPokemon, stat: "speed"},
		{text: "so sánh", intent: IntentAskPokemon},
		{text: "so sánh pikachu với pikachu", intent: IntentAskPokemon, pokemon: "pikachu"},
		{text: "chào bạn", intent: "greeting"},
		{text: "chào bạn, mình muốn hỏi chút chuyện khác", intent: IntentOutOfScope},
	}
	for _, c := range cases {
		r := ask(t, e, c.text, "")
		checkShape(t, c.text, r)
		m := r.Match
		if r.Intent != c.intent || strings.Join(m.Pokemon, ",") != c.pokemon || m.Type != c.typ || m.Stat != c.stat || m.Superlative != c.superlative {
			t.Errorf("%q: intent %s %+v, want %+v", c.text, r.Intent, m, c)
		}
	}
}

func TestAnswer_SameAnswerForBothUnicodeCompositions(t *testing.T) {
	e, _, _ := newTestEngine(t, first{})
	// "Pikachu tiến hóa", precomposed and decomposed.
	composed := "Pikachu ti\u1ebfn h\u00f3a"
	decomposed := "Pikachu tie\u0302\u0301n ho\u0301a"
	a, b := ask(t, e, composed, ""), ask(t, e, decomposed, "")
	if a.Intent != intentEvolution || b.Intent != intentEvolution || a.Match.Normalised != "pikachu tien hoa" || b.Match.Normalised != a.Match.Normalised {
		t.Fatalf("%+v / %+v", a.Match, b.Match)
	}
	a, b = ask(t, e, "Pikachu h\u1ec7 \u0111i\u1ec7n \u0111\u00fang kh\u00f4ng", ""), ask(t, e, "Pikachu he\u0323\u0302 \u0111ie\u0323\u0302n \u0111u\u0301ng kho\u0302ng", "")
	if a.Match.Type != "electric" || b.Match.Type != "electric" {
		t.Fatalf("%+v / %+v", a.Match, b.Match)
	}
}

func TestAnswer_EveryNameIsRecognised(t *testing.T) {
	e, _, _ := newTestEngine(t, first{})
	x, err := e.current(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range x.list {
		// The PokeAPI key and the name replies and suggestions write.
		for _, text := range []string{p.name, p.display, "chỉ số " + p.display} {
			q := e.rules.read(text, x)
			if len(q.pokemon) != 1 || q.pokemon[0] != p.id {
				t.Errorf("%q: found %v, want %d (%s)", text, q.pokemon, p.id, p.name)
			}
		}
	}
}

func TestAnswer_SpecialNames(t *testing.T) {
	e, _, _ := newTestEngine(t, first{})
	for text, want := range map[string]string{
		"mr-mime": "mr-mime", "Mr. Mime": "mr-mime", "mrmime": "mr-mime", "nidoran-f": "nidoran-f", "Nidoran♀": "nidoran-f",
		"Nidoran♂": "nidoran-m", "nidoran đực": "nidoran-m", "nidoran cái": "nidoran-f", "nidoran": "nidoran-f",
		"farfetchd": "farfetchd", "Farfetch'd": "farfetchd", "farfetch’d": "farfetchd", "ho oh": "ho-oh", "Porygon-Z": "porygon-z",
		"Type: Null": "type-null", "giratina": "giratina-altered", "deoxys": "deoxys-normal",
		"raichu alola": "raichu-alola", "Flabébé": "flabebe", "mew": "mew", "mewtwo": "mewtwo", "pokemon 25": "pikachu",
	} {
		r := ask(t, e, text, "")
		if !slices.Equal(r.Match.Pokemon, []string{want}) {
			t.Errorf("%q: %v, want %s", text, r.Match.Pokemon, want)
		}
	}
}

func TestAnswer_OrdinaryWordsAreNotNames(t *testing.T) {
	e, _, _ := newTestEngine(t, first{})
	for _, text := range []string{
		"hôm nay mình buồn quá bạn ơi", "hom nay minh buon qua ban oi", "chuyen nha minh khuyen nhung nguoi truong thanh",
		"thuong thuong chung ta nghieng ve phia truoc", "muốn đặt một chuyến bay đi Đà Nẵng", "tomorrow morning please remind me about the meeting",
		"what should I cook for dinner tonight", "write some python code to sort numbers", "where can I find the nearest station",
		"how much money is in my account", "never mind, forget it", "something else entirely",
		"giá điện thoại mới nhất", "my phone battery is running low", "what a beautiful wedding", "listen to the service channel",
		"the machine is watching a monkey cartoon", "máy tính bị hỏng rồi", "kể chuyện cười đi", "credit quiz voucher",
	} {
		r := ask(t, e, text, "")
		if len(r.Match.Pokemon) > 0 {
			t.Errorf("%q: read %v", text, r.Match.Pokemon)
		}
	}
}

func TestDistance(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{"pikachu", "pikachu", 0}, {"pikahcu", "pikachu", 1}, {"pikchu", "pikachu", 1}, {"pkiahcu", "pikachu", 2}, {"abc", "", 3}, {strings.Repeat("a", 60), "a", 48}} {
		if got := distance(c.a, c.b); got != c.want {
			t.Errorf("distance(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestAnswer_FollowUps(t *testing.T) {
	e, _, _ := newTestEngine(t, first{})
	talk := func(turns ...[3]string) {
		t.Helper()
		chatbotCtx := ""
		for _, turn := range turns {
			r := ask(t, e, turn[0], chatbotCtx)
			checkShape(t, turn[0], r)
			if r.Intent != turn[1] || strings.Join(r.Match.Pokemon, ",") != turn[2] {
				t.Errorf("%q: %s %v, want %s %s", turn[0], r.Intent, r.Match.Pokemon, turn[1], turn[2])
			}
			chatbotCtx = r.Context
		}
	}
	talk([3]string{"Pikachu", intentInfo, "pikachu"}, [3]string{"so sánh với Raichu", intentCompare, "pikachu,raichu"},
		[3]string{"còn tốc độ", intentStat, "pikachu"}, [3]string{"hệ lửa", intentListType, ""},
		[3]string{"có phải hệ điện không", intentTypeCheck, "pikachu"}, [3]string{"thời tiết", IntentOutOfScope, ""},
		[3]string{"cân nặng", intentBody, "pikachu"})
	talk([3]string{"so sánh", IntentAskPokemon, ""}, [3]string{"Pikachu", IntentAskPokemon, "pikachu"},
		[3]string{"Raichu", intentCompare, "pikachu,raichu"})
	talk([3]string{"tốc độ", IntentAskPokemon, ""}, [3]string{"Pikachu", intentStat, "pikachu"})
	talk([3]string{"có phải hệ lửa không", IntentAskPokemon, ""}, [3]string{"Pikachu", intentTypeCheck, "pikachu"})
	// A pending question is dropped once another one is asked.
	talk([3]string{"nặng bao nhiêu", IntentAskPokemon, ""}, [3]string{"Pikachu tiến hóa", intentEvolution, "pikachu"},
		[3]string{"Snorlax", intentInfo, "snorlax"})
}

func TestAnswer_BrokenContextIsIgnored(t *testing.T) {
	e, _, _ := newTestEngine(t, first{})
	encode := func(c chatbotContext) string { return c.encode() }
	for _, bad := range []string{
		"", "!!!", "bm90IGpzb24", strings.Repeat("A", maxContextLen+1),
		encode(chatbotContext{Pokemon: 999999}), encode(chatbotContext{Pending: "nope", Stat: "luck", Type: "x"}),
		encode(chatbotContext{Pending: intentTypeCheck}), encode(chatbotContext{Pending: intentStat}), encode(chatbotContext{Pending: intentTop}),
	} {
		r := ask(t, e, "tiến hóa thành gì", bad)
		if r.Intent != IntentAskPokemon {
			t.Errorf("context %q: %s %v", bad, r.Intent, r.Match.Pokemon)
		}
		r = ask(t, e, "Pikachu", bad)
		if r.Intent != intentInfo {
			t.Errorf("context %q: %s", bad, r.Intent)
		}
	}
	// api.md §17.2: the example context.
	if r := ask(t, e, "tiến hóa thành gì", "eyJwIjoyNX0"); r.Intent != intentEvolution || r.Match.Pokemon[0] != "pikachu" || !r.Match.FromContext {
		t.Errorf("example context: %s %+v", r.Intent, r.Match)
	}
}

// keys returns the JSON field names of v, sorted.
func keys(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

// api.md §17.2 and §17.3: field names of the reply and of all seven bubbles.
func TestReply_JSONFieldsFollowContract(t *testing.T) {
	e, _, _ := newTestEngine(t, first{})
	bubble := func(text, typ string) Bubble {
		t.Helper()
		for _, b := range ask(t, e, text, "").Bubbles {
			if b.Type == typ {
				return b
			}
		}
		t.Fatalf("%q: no %s bubble", text, typ)
		return Bubble{}
	}
	r := ask(t, e, "Pikachu tiến hóa thành gì", "")
	if got := keys(t, r); got != "actions bubbles context intent suggestions" {
		t.Errorf("reply: %s", got)
	}
	for _, c := range []struct{ text, typ, want string }{
		{"Pikachu", BubbleText, "text type"},
		{"ảnh của Pikachu", BubbleImage, "fallbackText imageUrl pokemonId type"},
		{"Pikachu", BubbleCard, "fallbackText pokemon type"},
		{"hệ lửa", BubbleList, "fallbackText items type"},
		{"chỉ số Pikachu", BubbleStats, "fallbackText pokemon stats total type"},
		{"Pikachu tiến hóa", BubbleEvolution, "chain fallbackText type"},
		{"pikachu vs raichu", BubbleCompare, "fallbackText left right type"},
	} {
		if got := keys(t, bubble(c.text, c.typ)); got != c.want {
			t.Errorf("%s: %s, want %s", c.typ, got, c.want)
		}
	}
	cmpB := bubble("pikachu vs raichu", BubbleCompare)
	if got := keys(t, cmpB.Left); got != "heightDecimeters pokemon stats total weightHectograms" {
		t.Errorf("compare side: %s", got)
	}
	if got := keys(t, cmpB.Left.Pokemon); got != "id imageUrl name thumbnailUrl types" {
		t.Errorf("pokemon item: %s", got)
	}
	chain := bubble("Pikachu tiến hóa", BubbleEvolution)
	if chain.FallbackText != "Pichu → Pikachu → Raichu" || chain.Chain.Pokemon.ID != 172 || chain.Chain.Condition != nil ||
		chain.Chain.EvolvesTo[0].Pokemon.ImageURL != "https://img.test/images/artwork/25.png" ||
		keys(t, chain.Chain) != "condition evolvesTo pokemon" {
		t.Errorf("chain: %q %+v", chain.FallbackText, chain.Chain)
	}
	if branches := bubble("eevee tiến hóa", BubbleEvolution).FallbackText; !strings.HasPrefix(branches, "Eevee → Vaporeon / Jolteon / Flareon") {
		t.Errorf("branches: %q", branches)
	}
}

func TestReply_Texts(t *testing.T) {
	e, _, _ := newTestEngine(t, first{})
	for question, want := range map[string]string{
		"Pikachu hệ gì":                  "Pikachu thuộc hệ điện.",
		"Charizard có phải hệ lửa không": "Charizard có hệ lửa. Hệ của Charizard: lửa, bay.",
		"Pikachu có phải hệ lửa không":   "Pikachu không phải hệ lửa. Hệ của Pikachu: điện.",
		"Pikachu cao nặng, chiều cao":    "Pikachu cao 0,4 m, nặng 6,0 kg.",
		"tốc độ của Pikachu":             "Tốc độ của Pikachu: 90.",
		"kỹ năng của Pikachu":            "Kỹ năng của Pikachu: Static, Lightning Rod (ẩn).",
		"chỉ số Pikachu":                 "Chỉ số cơ bản của Pikachu (tổng 320):",
		"con nào nhanh nhất":             "Các Pokémon nhanh nhất:",
		"Pokémon hệ nước mạnh nhất":      "Các Pokémon mạnh nhất hệ nước:",
		"mr mime tiến hóa":               "Chuỗi tiến hóa của Mr. Mime:",
		"Lucario":                        "Lucario (#448), hệ giác đấu, thép:",
		"Charizard sợ hệ gì":             "Mình chưa có dữ liệu khắc chế hệ. Bạn xem thử chỉ số hoặc hệ của Pokémon nhé.",
	} {
		if got := ask(t, e, question, "").Bubbles[0].Text; got != want {
			t.Errorf("%q: %q, want %q", question, got, want)
		}
	}
	// No evolution: a sentence instead of the chain, still an answer.
	r := ask(t, e, "Lapras tiến hóa", "")
	if len(r.Bubbles) != 1 || r.Bubbles[0].Text != "Lapras không tiến hóa." || !r.Chargeable {
		t.Errorf("lapras: %+v", r.Bubbles)
	}
}

func TestReply_Lists(t *testing.T) {
	e, _, _ := newTestEngine(t, &cycle{})
	names := func(text string) []string {
		t.Helper()
		r := ask(t, e, text, "")
		if len(r.Bubbles) != 2 || len(r.Bubbles[1].Items) == 0 || len(r.Bubbles[1].Items) > maxList {
			t.Fatalf("%q: %+v", text, r.Bubbles)
		}
		var out []string
		for _, it := range r.Bubbles[1].Items {
			if it.ID >= firstFormID || it.Types == nil {
				t.Errorf("%q: %+v", text, it)
			}
			out = append(out, it.Name)
		}
		return out
	}
	// Only Pokémon with cached details can be ranked.
	if got := names("con nào nhanh nhất"); got[0] != "deoxys-normal" || got[1] != "jolteon" {
		t.Errorf("fastest: %v", got)
	}
	if got := names("con nào chậm nhất"); got[0] != "snorlax" {
		t.Errorf("slowest: %v", got)
	}
	if got := names("pokemon hệ rồng"); len(got) != maxList {
		t.Errorf("dragons: %v", got)
	}
	if got := names("danh sách yêu thích"); !slices.Equal(got, []string{"pikachu", "charizard"}) {
		t.Errorf("favourites: %v", got)
	}
}

func TestReply_Favourites(t *testing.T) {
	e, _, _ := newTestEngine(t, first{})
	answer := func(f func(context.Context) ([]int64, error)) (Reply, error) {
		return e.Answer(context.Background(), Query{Text: "danh sách yêu thích của tôi", Favourites: f})
	}
	r, err := answer(favouritesOf())
	if err != nil || r.Chargeable || r.Bubbles[0].Text != "Bạn chưa thích Pokémon nào." {
		t.Errorf("empty: %v %+v", err, r)
	}
	r, err = answer(nil)
	if err != nil || r.Chargeable || r.Bubbles[0].Text != "Bạn cần đăng nhập để dùng phần này." {
		t.Errorf("no user: %v %+v", err, r)
	}
	if _, err = answer(func(context.Context) ([]int64, error) { return nil, io.ErrUnexpectedEOF }); err == nil {
		t.Error("want the store error")
	}
}

func TestReply_MissingDataIsFreeAndKeepsTheCard(t *testing.T) {
	e, store, _ := newTestEngine(t, first{})
	rows := slices.Clone(testRows())
	for i := range rows {
		if rows[i].ID == 10 { // caterpie: nothing cached at all
			rows[i].Types, rows[i].ImageStatus = "[]", "pending"
		}
	}
	store.rows = rows
	for _, text := range []string{
		"Caterpie", "Caterpie hệ gì", "Caterpie có phải hệ lửa không", "ảnh của Caterpie", "Caterpie tiến hóa",
		"Caterpie nặng bao nhiêu", "tốc độ của Caterpie", "chỉ số Caterpie", "kỹ năng của Caterpie",
		"pikachu vs caterpie", "caterpie vs pikachu",
	} {
		r := ask(t, e, text, "")
		checkShape(t, text, r)
		if r.Chargeable || len(r.Bubbles) != 2 || r.Bubbles[1].Type != BubbleCard || r.Bubbles[1].Pokemon.Name != "caterpie" ||
			!strings.Contains(r.Bubbles[0].Text, "Caterpie") {
			t.Errorf("%q: %v %+v", text, r.Chargeable, r.Bubbles)
		}
		checkSuggestions(t, e, text, r)
	}
}

func TestReply_EmptyCatalog(t *testing.T) {
	e, store, _ := newTestEngine(t, first{})
	store.rows = nil
	for _, text := range []string{"Pikachu", "con nào nhanh nhất", "hệ lửa", "pokemon ngẫu nhiên", "danh sách yêu thích", "xin chào"} {
		r := ask(t, e, text, "")
		checkShape(t, text, r)
		if r.Chargeable {
			t.Errorf("%q charged without data", text)
		}
	}
}

// Every suggestion of every answer about every Pokémon with data, and about one
// without, is understood.
func TestSuggestions_AlwaysMatchAnIntent(t *testing.T) {
	e, _, _ := newTestEngine(t, &cycle{})
	x, err := e.current(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	templates := []string{"%s", "%s hệ gì", "%s có phải hệ lửa không", "tiến hóa của %s", "chỉ số %s", "kỹ năng của %s",
		"%s nặng bao nhiêu", "tốc độ của %s", "hp của %s", "tấn công đặc biệt của %s", "phòng thủ của %s", "ảnh của %s",
		"%s vs pikachu", "%s yếu điểm", "%s chiêu gì", "bắt %s ở đâu"}
	var questions []string
	for _, p := range x.list {
		if p.detail != nil || p.id == 10 {
			for _, tpl := range templates {
				questions = append(questions, strings.Replace(tpl, "%s", p.display, 1))
			}
		}
	}
	for _, typ := range typeKeys {
		label := e.rules.file.Labels.Types[typ]
		questions = append(questions, "Pokémon hệ "+label, "Pokémon hệ "+label+" mạnh nhất")
	}
	for _, label := range e.rules.file.Labels.Superlatives {
		questions = append(questions, "con nào "+label)
	}
	questions = append(questions, "pokemon ngẫu nhiên", "cảm ơn", "giúp gì", "hello", "so sánh", "nặng bao nhiêu")
	for _, text := range questions {
		r := ask(t, e, text, "")
		checkShape(t, text, r)
		checkSuggestions(t, e, text, r)
		if t.Failed() {
			t.FailNow()
		}
	}
	bubbles, suggestions := e.Intro()
	checkSuggestions(t, e, "intro", Reply{Suggestions: suggestions})
	if len(bubbles) != 1 || bubbles[0].Text == "" {
		t.Errorf("intro: %+v", bubbles)
	}
}

func TestEngine_ReloadsWhenDataChanges(t *testing.T) {
	e, store, clk := newTestEngine(t, first{})
	rows := testRows()
	store.rows = rows[:30]
	if r := ask(t, e, "Snorlax", ""); r.Intent != IntentOutOfScope {
		t.Fatalf("before: %s", r.Intent)
	}
	store.mu.Lock()
	store.rows, store.sig = rows, db.ChatbotSignature{Details: 1}
	store.mu.Unlock()
	if r := ask(t, e, "Snorlax", ""); r.Intent != IntentOutOfScope || store.loads.Load() != 1 {
		t.Fatalf("too early: %s, %d loads", r.Intent, store.loads.Load())
	}
	clk.advance(refreshEvery)
	if r := ask(t, e, "Snorlax", ""); r.Intent != intentInfo || store.loads.Load() != 2 {
		t.Fatalf("after: %s, %d loads", r.Intent, store.loads.Load())
	}
	// Unchanged data is not read again; a failing store keeps the old index.
	clk.advance(refreshEvery)
	ask(t, e, "Snorlax", "")
	store.mu.Lock()
	store.err = io.ErrUnexpectedEOF
	store.mu.Unlock()
	clk.advance(refreshEvery)
	if r := ask(t, e, "Snorlax", ""); r.Intent != intentInfo || store.loads.Load() != 2 {
		t.Fatalf("broken store: %s, %d loads", r.Intent, store.loads.Load())
	}

	fresh, broken, _ := newTestEngine(t, first{})
	broken.err = io.ErrUnexpectedEOF
	if _, err := fresh.Answer(context.Background(), Query{Text: "Pikachu"}); err == nil {
		t.Fatal("want an error without any index")
	}
}

func TestEngine_ConcurrentAnswersDuringReload(t *testing.T) {
	e, store, clk := newTestEngine(t, nil)
	store.rows = testRows()[:200]
	var wg sync.WaitGroup
	for worker := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 30 {
				if worker == 0 {
					store.mu.Lock()
					store.sig.Details = int64(i)
					store.mu.Unlock()
					clk.advance(refreshEvery)
				}
				r, err := e.Answer(context.Background(), Query{Text: "Pikachu tiến hóa"})
				if err != nil || r.Intent != intentEvolution {
					t.Errorf("%v %s", err, r.Intent)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func TestParseRules_RejectsBrokenFiles(t *testing.T) {
	broken := func(name, old, replacement string) {
		t.Helper()
		if !bytes.Contains(rulesJSON, []byte(old)) {
			t.Fatalf("%s: %q not in rules.json", name, old)
		}
		if _, err := parseRules(bytes.Replace(rulesJSON, []byte(old), []byte(replacement), 1)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	broken("not json", `{`, `[`)
	broken("unknown field", `"needs": {}`, `"need": {}`)
	broken("unknown intent", `"id": "greeting"`, `"id": "greet"`)
	broken("duplicate intent", `"id": "bye"`, `"id": "thanks"`)
	broken("bad bubble", `"compare"],`, `"compare3"],`)
	broken("bad needs", `"pokemon": 2`, `"pokemon": 3`)
	broken("bad when", `"when": {"pokemon": 0}`, `"when": {"type": 0}`)
	broken("pattern with diacritics", `"khac che"`, `"khắc chế"`)
	broken("unknown placeholder", `{pokemon} đây:`, `{pokemons} đây:`)
	broken("too few wordings", `"Hẹn gặp lại bạn!", `, ``)
	broken("unknown type", `"fire": [`, `"lava": [`)
	broken("label not a phrase", `"speed": "Tốc độ"`, `"speed": "Vận tốc"`)
	broken("shortcut", `"ko": "khong"`, `"ko": "không"`)
	broken("fuzzy", `"minLength": 5`, `"minLength": 1`)
	if _, err := parseRules(append(slices.Clone(rulesJSON), "{}"...)); err == nil {
		t.Error("trailing data accepted")
	}
}

func TestAnswer_LongInputIsCut(t *testing.T) {
	e, _, _ := newTestEngine(t, first{})
	r := ask(t, e, strings.Repeat("a ", 5000)+"pikachu", "")
	if len(r.Match.Pokemon) != 0 || len([]rune(r.Match.Normalised)) > maxTextRunes {
		t.Errorf("%+v", r.Match)
	}
	if r := ask(t, e, strings.Repeat("pikachu ", 100), ""); r.Intent != intentInfo {
		t.Errorf("%s", r.Intent)
	}
}

func TestAnswer_ThousandQuestionsUnderASecond(t *testing.T) {
	e, _, _ := newTestEngine(t, nil)
	var questions []string
	for _, rule := range e.Rules() {
		questions = append(questions, rule.Examples...)
	}
	for _, n := range e.rules.file.NegativeExamples {
		questions = append(questions, n.Text)
	}
	questions = append(questions, "pikahcu charizrad bulbasuar", strings.Repeat("zzzzzzz ", 25))
	ask(t, e, "Pikachu", "") // build the index
	start := time.Now()
	for i := range 1000 {
		ask(t, e, questions[i%len(questions)], "")
	}
	took := time.Since(start)
	t.Logf("1000 questions in %s", took)
	if took > time.Second {
		t.Errorf("1000 questions took %s", took)
	}
}

func FuzzAnswer(f *testing.F) {
	for _, seed := range [][2]string{
		{"Pikachu tiến hóa thành gì", ""}, {"so sánh pikachu với raichu", "eyJwIjoyNX0"}, {"còn tốc độ", "eyJwIjo2LCJpIjoiY29tcGFyZSJ9"},
		{"pokemon số 99999999999999999999", "!!!"}, {"hệ", "bnVsbA"}, {"♀♂'’ \u0301\u0302 đĐ", "W10"}, {"\xff\xfe\x00", "eyJpIjoidHlwZV9jaGVjayJ9"},
		{"ｐｉｋａｃｈｕ ½ ﷺﷺﷺ", ""}, {"ss fav bn ko", "eyJpIjoiZmF2b3VyaXRlcyJ9"}, {"con so 25 so 6 pokemon so so", ""},
	} {
		f.Add(seed[0], seed[1])
	}
	e, _, _ := newTestEngine(f, &cycle{})
	f.Fuzz(func(t *testing.T, text, chatbotCtx string) {
		r := ask(t, e, text, chatbotCtx)
		checkShape(t, text, r)
		checkShape(t, text, ask(t, e, text, r.Context))
	})
}
