package chatbot

// Mỗi loại câu hỏi một hàm: chi tiết, so sánh, xếp hạng, theo hệ, yêu thích, ngẫu nhiên.

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/pokemon"
)

// maxList is the longest pokemon_list bubble (api.md §17.3).
const maxList = 10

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

func (b *builder) statsText(p *entry, total int) string {
	labels := b.e.rules.file.Labels.Stats
	parts := make([]string, 0, len(p.detail.Stats))
	for _, s := range p.detail.Stats {
		parts = append(parts, cmp.Or(labels[s.Name], s.Name)+" "+strconv.Itoa(s.BaseValue))
	}
	return fmt.Sprintf("%s: %s (tổng %d)", p.display, strings.Join(parts, ", "), total)
}

// decimal writes a value in tenths the Vietnamese way: 4 -> "0,4".
func decimal(tenths int) string {
	return fmt.Sprintf("%d,%d", tenths/10, tenths%10)
}
