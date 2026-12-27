package chatbot

// Dựng câu trả lời (docs/api.md §17.2, §17.3): bubble mang đủ dữ liệu để app không phải gọi thêm API.

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon/pokeapi"
)

// maxList is the longest pokemon_list bubble (api.md §17.3).
const maxList = 10

// Bubble is one piece of an answer. Only the fields of its Type are set.
type Bubble struct {
	Type         string `json:"type"`
	Text         string `json:"text,omitempty"`
	FallbackText string `json:"fallbackText,omitempty"` // every type but text

	PokemonID int64                  `json:"pokemonId,omitempty"` // image
	ImageURL  string                 `json:"imageUrl,omitempty"`  // image
	Pokemon   *pokemon.Item          `json:"pokemon,omitempty"`   // pokemon_card, stats
	Items     []pokemon.Item         `json:"items,omitempty"`     // pokemon_list
	Stats     []pokeapi.DetailStat   `json:"stats,omitempty"`     // stats
	Total     int                    `json:"total,omitempty"`     // stats
	Chain     *pokemon.EvolutionView `json:"chain,omitempty"`     // evolution_chain
	Left      *CompareSide           `json:"left,omitempty"`      // compare
	Right     *CompareSide           `json:"right,omitempty"`     // compare
}

// CompareSide is one half of a compare bubble.
type CompareSide struct {
	Pokemon          pokemon.Item         `json:"pokemon"`
	Stats            []pokeapi.DetailStat `json:"stats"`
	Total            int                  `json:"total"`
	HeightDecimeters int                  `json:"heightDecimeters"`
	WeightHectograms int                  `json:"weightHectograms"`
}

// Reply is the answer to one question, without the credit fields.
type Reply struct {
	Intent      string   `json:"intent"`
	Bubbles     []Bubble `json:"bubbles"`
	Suggestions []string `json:"suggestions"`
	Actions     []string `json:"actions"`
	Context     string   `json:"context"`
	// Chargeable: a question about Pokémon was answered (api.md §17.2).
	Chargeable bool  `json:"-"`
	Match      Match `json:"-"`
}

type vars map[string]string

// render fills the placeholders; ok is false when one has no value.
func render(s string, v vars) (string, bool) {
	ok := true
	out := placeholderRe.ReplaceAllStringFunc(s, func(m string) string {
		val := v[m[1:len(m)-1]]
		ok = ok && val != ""
		return val
	})
	return out, ok
}

// say picks one wording.
func (e *Engine) say(variants []string, v vars) string {
	s, _ := render(variants[e.rand.IntN(len(variants))], v)
	return s
}

// builder collects one answer.
type builder struct {
	e     *Engine
	x     *index
	in    *intent
	v     vars
	reply Reply
}

func (b *builder) text(variants []string) {
	b.reply.Bubbles = append(b.reply.Bubbles, Bubble{Type: BubbleText, Text: b.e.say(variants, b.v)})
}

// answered is a successful answer with data.
func (b *builder) answered(bubbles ...Bubble) {
	b.text(b.in.Replies)
	b.reply.Bubbles = append(b.reply.Bubbles, bubbles...)
	b.reply.Chargeable = !b.in.Free
}

// noData is the free answer for a Pokémon whose data is not cached yet; its
// card still opens the detail screen, which fetches it.
func (b *builder) noData(p *entry) {
	b.v["pokemon"] = p.display
	b.text(b.e.rules.file.Replies.NoData)
	b.reply.Bubbles = append(b.reply.Bubbles, card(p))
}

func (e *Engine) reply(ctx context.Context, x *index, q question, d decision, c chatbotContext,
	favourites func(context.Context) ([]int64, error)) (Reply, error) {
	f := e.rules.file
	b := &builder{e: e, x: x, in: d.intent, v: vars{}, reply: Reply{Actions: []string{}}}
	next := chatbotContext{Pokemon: c.Pokemon}
	if len(d.pokemon) > 0 {
		next.Pokemon = d.pokemon[0]
	}
	var suggest []string
	switch {
	case d.intent == nil && e.rules.inScope(q):
		b.reply.Intent = IntentNotUnderstood
		b.text(f.Replies.NotUnderstood)
		suggest = f.FallbackSuggest
	case d.intent == nil:
		b.reply.Intent = IntentOutOfScope
		b.text(f.Replies.OutOfScope)
		suggest = f.FallbackSuggest
	case d.ask:
		b.reply.Intent = IntentAskPokemon
		b.text(f.Replies.AskPokemon)
		next.Pending, next.Stat, next.Type = d.intent.ID, d.stat, d.typ
		// Names to tap, without the one already chosen (comparing needs two).
		for _, id := range []int64{25, 6, 133} {
			if p := x.byID[id]; p != nil && id != next.Pokemon {
				suggest = append(suggest, p.display)
			}
		}
	default:
		b.reply.Intent = d.intent.ID
		suggest = d.intent.Suggest
		// Unsupported questions still suggest something about the last Pokémon.
		if p := x.byID[next.Pokemon]; p != nil {
			b.setPokemon(p)
		}
		if err := b.build(ctx, d, &next, favourites); err != nil {
			return Reply{}, err
		}
	}
	b.reply.Suggestions = []string{}
	for _, s := range suggest {
		if out, ok := render(s, b.v); ok && !slices.Contains(b.reply.Suggestions, out) {
			b.reply.Suggestions = append(b.reply.Suggestions, out)
		}
	}
	if len(b.reply.Suggestions) == 0 && len(suggest) > 0 {
		b.reply.Suggestions = slices.Clone(f.FallbackSuggest)
	}
	b.reply.Context = next.encode()
	return b.reply, nil
}

// setPokemon fills the placeholders about the main Pokémon.
func (b *builder) setPokemon(p *entry) {
	labels := b.e.rules.file.Labels.Types
	b.v["pokemon"], b.v["id"] = p.display, strconv.FormatInt(p.id, 10)
	names := make([]string, len(p.item.Types))
	for i, t := range p.item.Types {
		names[i] = cmp.Or(labels[t], t)
	}
	b.v["types"] = strings.Join(names, ", ")
	if len(names) > 0 {
		b.v["type1"] = names[0]
	}
	// Something to compare with: what it evolves into or from, else a famous one.
	rival := int64(25)
	if p.id == rival {
		rival = 26
	}
	if p.detail != nil {
		if prev, ok := parentNode(p.detail.EvolutionChain, int(p.id)); ok {
			rival = int64(prev.Pokemon.ID)
		}
		if n, ok := findNode(p.detail.EvolutionChain, int(p.id)); ok && len(n.EvolvesTo) > 0 {
			if next := b.x.byID[int64(n.EvolvesTo[0].Pokemon.ID)]; next != nil {
				b.v["nextEvolution"], rival = next.display, next.id
			}
		}
	}
	if r := b.x.byID[rival]; r != nil && r.id != p.id {
		b.v["rival"] = r.display
	}
}

func (b *builder) build(ctx context.Context, d decision, next *chatbotContext,
	favourites func(context.Context) ([]int64, error)) error {
	f := b.e.rules.file
	var p *entry
	if len(d.pokemon) > 0 {
		p = b.x.byID[d.pokemon[0]]
	}
	if d.typ != "" {
		b.v["type"] = f.Labels.Types[d.typ]
	}
	// Intents about one Pokémon need it; decide() guarantees it is there.
	switch d.intent.ID {
	case intentCompare:
		b.compare(p, b.x.byID[d.pokemon[1]])
	case intentTop:
		b.top(d.superlative, d.typ)
	case intentListType:
		b.listType(d.typ)
	case intentFavourite:
		return b.favourites(ctx, favourites)
	case intentRandom:
		b.random(next)
	case intentTypeCheck:
		if len(p.item.Types) == 0 {
			b.noData(p)
			return nil
		}
		b.v["verdict"] = "không phải"
		if slices.Contains(p.item.Types, d.typ) {
			b.v["verdict"] = "có"
		}
		b.answered(card(p))
	case intentTypeOf, intentInfo:
		if len(p.item.Types) == 0 {
			b.noData(p)
			return nil
		}
		b.answered(card(p))
	case intentImage:
		if !p.cached {
			b.noData(p)
			return nil
		}
		b.answered(Bubble{Type: BubbleImage, FallbackText: p.display, PokemonID: p.id, ImageURL: p.item.ImageURL})
	case intentEvolution, intentBody, intentStat, intentStats, intentAbilities:
		if p.detail == nil {
			b.noData(p)
			return nil
		}
		b.detailAnswer(p, d)
	default:
		b.answered()
	}
	return nil
}

func (b *builder) detailAnswer(p *entry, d decision) {
	switch d.intent.ID {
	case intentEvolution:
		root := p.detail.EvolutionChain
		if len(root.EvolvesTo) == 0 {
			b.text(d.intent.EmptyReplies)
			b.reply.Chargeable = true
			return
		}
		view := b.x.evolutionView(root)
		b.answered(Bubble{Type: BubbleEvolution, FallbackText: b.x.chainText(root), Chain: &view})
	case intentBody:
		b.v["heightM"] = decimal(p.detail.HeightDecimeters)
		b.v["weightKg"] = decimal(p.detail.WeightHectograms)
		b.answered()
	case intentStat:
		value, ok := p.stat(d.stat)
		if !ok {
			b.noData(p)
			return
		}
		b.v["statLabel"] = b.e.rules.file.Labels.Stats[d.stat]
		b.v["statValue"] = strconv.Itoa(value)
		b.answered()
	case intentStats:
		total, ok := p.stat("total")
		if !ok {
			b.noData(p)
			return
		}
		b.v["statTotal"] = strconv.Itoa(total)
		item := p.item
		b.answered(Bubble{Type: BubbleStats, FallbackText: b.statsText(p, total), Pokemon: &item, Stats: p.detail.Stats, Total: total})
	case intentAbilities:
		names := make([]string, len(p.detail.Abilities))
		for i, a := range p.detail.Abilities {
			names[i] = displayName(a.Name, nil)
			if a.IsHidden {
				names[i] += " (ẩn)"
			}
		}
		if len(names) == 0 {
			b.noData(p)
			return
		}
		b.v["abilities"] = strings.Join(names, ", ")
		b.answered()
	}
}

func (b *builder) compare(l, r *entry) {
	b.v["pokemon1"], b.v["pokemon2"] = l.display, r.display
	side := func(p *entry) *CompareSide {
		total, ok := p.stat("total")
		if !ok {
			return nil
		}
		return &CompareSide{
			Pokemon: p.item, Stats: p.detail.Stats, Total: total,
			HeightDecimeters: p.detail.HeightDecimeters, WeightHectograms: p.detail.WeightHectograms,
		}
	}
	left, right := side(l), side(r)
	switch {
	case left == nil:
		b.noData(l)
	case right == nil:
		b.noData(r)
	default:
		text := b.statsText(l, left.Total) + " | " + b.statsText(r, right.Total)
		b.answered(Bubble{Type: BubbleCompare, FallbackText: text, Left: left, Right: right})
	}
}

// top ranks by a superlative: biggest first, or smallest for "-key".
func (b *builder) top(superlative, typ string) {
	f := b.e.rules.file
	key, smallest := strings.CutPrefix(superlative, "-")
	b.v["superlative"] = f.Labels.Superlatives[superlative]
	if typ != "" {
		b.v["typeSuffix"] = " hệ " + f.Labels.Types[typ]
	}
	type ranked struct {
		p     *entry
		value int
	}
	var all []ranked
	for _, p := range b.x.list {
		if v, ok := p.stat(key); ok && p.id < firstFormID && (typ == "" || slices.Contains(p.item.Types, typ)) {
			all = append(all, ranked{p, v})
		}
	}
	slices.SortFunc(all, func(x, y ranked) int {
		order := cmp.Compare(y.value, x.value)
		if smallest {
			order = -order
		}
		return cmp.Or(order, cmp.Compare(x.p.id, y.p.id))
	})
	list := make([]*entry, 0, maxList)
	for _, r := range all[:min(len(all), maxList)] {
		list = append(list, r.p)
	}
	b.list(list, f.Replies.NoResults)
}

// listType shows a random handful of one type, in catalog order.
func (b *builder) listType(typ string) {
	var all []int
	for i, p := range b.x.list {
		if p.id < firstFormID && slices.Contains(p.item.Types, typ) {
			all = append(all, i)
		}
	}
	n := min(len(all), maxList)
	for i := range n { // partial Fisher-Yates
		j := i + b.e.rand.IntN(len(all)-i)
		all[i], all[j] = all[j], all[i]
	}
	picked := all[:n]
	slices.Sort(picked)
	list := make([]*entry, n)
	for i, k := range picked {
		list[i] = b.x.list[k]
	}
	b.list(list, b.e.rules.file.Replies.NoResults)
}

func (b *builder) favourites(ctx context.Context, favourites func(context.Context) ([]int64, error)) error {
	if favourites == nil {
		b.text(b.e.rules.file.Replies.LoginRequired)
		return nil
	}
	ids, err := favourites(ctx)
	if err != nil {
		return fmt.Errorf("chatbot favourites: %w", err)
	}
	var list []*entry
	for _, id := range ids {
		if p := b.x.byID[id]; p != nil && len(list) < maxList {
			list = append(list, p)
		}
	}
	b.list(list, b.in.EmptyReplies)
	return nil
}

// list answers with a pokemon_list, or with a free empty wording.
func (b *builder) list(list []*entry, empty []string) {
	if len(list) == 0 {
		b.text(empty)
		return
	}
	items := make([]pokemon.Item, len(list))
	names := make([]string, len(list))
	for i, p := range list {
		items[i], names[i] = p.item, p.display
	}
	b.v["result1"] = names[0]
	if len(names) > 1 {
		b.v["result2"] = names[1]
	}
	b.answered(Bubble{Type: BubbleList, FallbackText: strings.Join(names, ", "), Items: items})
}

// random picks a base-form Pokémon other than the one just talked about.
func (b *builder) random(next *chatbotContext) {
	var all []*entry
	for _, p := range b.x.list {
		if p.id < firstFormID && p.id != next.Pokemon && len(p.item.Types) > 0 {
			all = append(all, p)
		}
	}
	if len(all) == 0 {
		b.text(b.e.rules.file.Replies.NoResults)
		return
	}
	p := all[b.e.rand.IntN(len(all))]
	b.v = vars{}
	b.setPokemon(p)
	next.Pokemon = p.id
	b.answered(card(p))
}

func card(p *entry) Bubble {
	item := p.item
	text := p.display
	if len(item.Types) > 0 {
		text += " (" + strings.Join(item.Types, ", ") + ")"
	}
	return Bubble{Type: BubbleCard, FallbackText: text, Pokemon: &item}
}

func (b *builder) statsText(p *entry, total int) string {
	labels := b.e.rules.file.Labels.Stats
	parts := make([]string, 0, len(p.detail.Stats))
	for _, s := range p.detail.Stats {
		parts = append(parts, cmp.Or(labels[s.Name], s.Name)+" "+strconv.Itoa(s.BaseValue))
	}
	return fmt.Sprintf("%s: %s (tổng %d)", p.display, strings.Join(parts, ", "), total)
}

// evolutionView is the shape of evolutionChain of api.md §3.2.
func (x *index) evolutionView(n pokeapi.EvolutionNode) pokemon.EvolutionView {
	item := pokemon.Item{ID: int64(n.Pokemon.ID), Types: []string{}}
	if p := x.byID[item.ID]; p != nil {
		item = p.item
	} else {
		// Not in the catalog: the placeholder, as the detail endpoint does.
		item.ImageURL, item.ThumbnailURL = x.placeholder, x.placeholder
	}
	item.Name = n.Pokemon.Name
	v := pokemon.EvolutionView{Pokemon: item, Condition: n.Condition, EvolvesTo: make([]pokemon.EvolutionView, 0, len(n.EvolvesTo))}
	for _, c := range n.EvolvesTo {
		v.EvolvesTo = append(v.EvolvesTo, x.evolutionView(c))
	}
	return v
}

// chainText is "Pichu → Pikachu → Raichu", branches separated by " / ".
func (x *index) chainText(n pokeapi.EvolutionNode) string {
	name := displayName(n.Pokemon.Name, x.special)
	if len(n.EvolvesTo) == 0 {
		return name
	}
	next := make([]string, len(n.EvolvesTo))
	for i, c := range n.EvolvesTo {
		next[i] = x.chainText(c)
	}
	return name + " → " + strings.Join(next, " / ")
}

// decimal writes a value in tenths the Vietnamese way: 4 -> "0,4".
func decimal(tenths int) string {
	return fmt.Sprintf("%d,%d", tenths/10, tenths%10)
}
