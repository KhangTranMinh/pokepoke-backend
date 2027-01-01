package chatbot

// Dựng câu trả lời (docs/api.md §17.2, §17.3): bubble mang đủ dữ liệu để app không phải gọi thêm API.

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
)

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
