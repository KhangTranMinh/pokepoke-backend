package chatbot

// Câu hỏi đã đọc xong (question.go): chọn mẫu câu đầu tiên thỏa điều kiện, theo thứ tự trong rules.json.

import (
	"slices"
	"strings"
)

type keyPhrase struct {
	key string
	p   phrase
	// prefixed: only after a type prefix ("he lua").
	prefixed bool
}

type intent struct {
	intentRule
	patterns, followUp []phrase
}

// ruleSet is rules.json prepared for matching.
type ruleSet struct {
	file           *ruleFile
	intents        map[string]*intent
	order          []*intent
	numberPrefixes []phrase // longest first
	types          []keyPhrase
	stats          []keyPhrase // longest first
	superlatives   []keyPhrase // longest first
	scope          map[string]bool
	// vocabulary are the words of the rules: never read as a misspelled name.
	vocabulary map[string]bool
}

func newRuleSet(f *ruleFile) *ruleSet {
	r := &ruleSet{file: f, intents: map[string]*intent{}, scope: map[string]bool{}, vocabulary: map[string]bool{}}
	words := func(p phrase) phrase {
		for _, t := range p {
			r.vocabulary[t.s] = true
		}
		return p
	}
	phrases := func(list []string) []phrase {
		out := make([]phrase, len(list))
		for i, s := range list {
			out[i] = words(newPhrase(s))
		}
		return out
	}
	for _, rule := range f.Intents {
		in := &intent{intentRule: rule, patterns: phrases(rule.Patterns), followUp: phrases(rule.FollowUp)}
		r.order = append(r.order, in)
		r.intents[rule.ID] = in
	}
	r.numberPrefixes = phrases(f.PokemonNumberPrefixes)
	slices.SortStableFunc(r.numberPrefixes, func(a, b phrase) int { return len(b) - len(a) })
	keyed := func(m map[string][]string) []keyPhrase {
		var out []keyPhrase
		for key, list := range m {
			for _, s := range list {
				out = append(out, keyPhrase{key: key, p: words(newPhrase(s))})
			}
		}
		// Longest first, then by key and words: map order must not matter.
		slices.SortFunc(out, func(a, b keyPhrase) int {
			if len(a.p) != len(b.p) {
				return len(b.p) - len(a.p)
			}
			if c := strings.Compare(a.key, b.key); c != 0 {
				return c
			}
			return slices.CompareFunc(a.p, b.p, func(x, y token) int { return strings.Compare(x.s+x.marks, y.s+y.marks) })
		})
		return out
	}
	r.stats, r.superlatives = keyed(f.Stats), keyed(f.Superlatives)
	for _, prefix := range phrases(f.TypePrefixes) {
		for _, t := range keyed(f.Types) {
			r.types = append(r.types, keyPhrase{key: t.key, p: append(slices.Clone(prefix), t.p...), prefixed: true})
		}
		for _, key := range typeKeys {
			r.types = append(r.types, keyPhrase{key: key, p: append(slices.Clone(prefix), words(newPhrase(key))...), prefixed: true})
		}
	}
	for _, key := range typeKeys {
		r.types = append(r.types, keyPhrase{key: key, p: words(newPhrase(key))})
	}
	slices.SortStableFunc(r.types, func(a, b keyPhrase) int { return len(b.p) - len(a.p) })
	for _, w := range f.ScopeWords {
		r.scope[plain(w)] = true
		r.vocabulary[plain(w)] = true
	}
	for _, w := range f.IgnoreWords {
		r.vocabulary[plain(w)] = true
	}
	for short, full := range f.Shortcuts {
		r.vocabulary[short] = true
		words(newPhrase(full))
	}
	return r
}

// decision is the chosen intent and what it is about.
type decision struct {
	intent      *intent // nil: notUnderstood or outOfScope
	entities            // pokemon includes the one taken from the context
	pattern     string
	fromContext bool
	ask         bool // the intent lacks a Pokémon
}

func (r *ruleSet) decide(q question, c chatbotContext) decision {
	d := r.first(q, c)
	// The answer to "which Pokémon?" is usually just a name.
	if c.Pending != "" && len(q.pokemon) > 0 && (d.intent == nil || d.intent.ID == intentInfo) {
		p := decision{intent: r.intents[c.Pending], entities: q.entities, fromContext: true}
		p.stat, p.typ = c.Stat, c.Type
		need := p.intent.Needs["pokemon"]
		p.pokemon = fill(q.pokemon, c.Pokemon, need)
		p.ask = len(p.pokemon) < need
		return p
	}
	return d
}

// fill adds the Pokémon of the context, first, when one is lacking.
func fill(have []int64, last int64, need int) []int64 {
	if len(have) >= need || last == 0 || slices.Contains(have, last) {
		return have
	}
	return append([]int64{last}, have...)
}

// first returns the first intent of the file that fits the question.
func (r *ruleSet) first(q question, c chatbotContext) decision {
	for _, in := range r.order {
		if in.MaxWords > 0 && len(q.words) > in.MaxWords {
			continue
		}
		if n, ok := in.When["pokemon"]; ok && len(q.pokemon) != n {
			continue
		}
		if (in.Needs["type"] > 0 && q.typ == "") || (in.Needs["stat"] > 0 && q.stat == "") ||
			(in.Needs["superlative"] > 0 && q.superlative == "") {
			continue
		}
		pattern, hit := q.has(in.patterns)
		follow, followed := q.has(in.followUp)
		if len(in.patterns) > 0 && !hit && !followed {
			continue
		}
		d := decision{intent: in, entities: q.entities, pattern: pattern}
		if pattern == "" {
			d.pattern = follow
		}
		need := in.Needs["pokemon"]
		if len(q.pokemon) >= need {
			return d
		}
		if !hit && !followed && !in.FillAlways {
			continue
		}
		d.pokemon = fill(q.pokemon, c.Pokemon, need)
		d.fromContext = len(d.pokemon) > len(q.pokemon)
		d.ask = len(d.pokemon) < need
		return d
	}
	return decision{entities: q.entities}
}

func (r *ruleSet) inScope(q question) bool {
	return slices.ContainsFunc(q.words, func(t token) bool { return r.scope[t.s] })
}
