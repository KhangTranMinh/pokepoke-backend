package chatbot

// Hiểu câu hỏi: tìm Pokémon, hệ, chỉ số, "... nhất" trong câu, rồi chọn mẫu câu đầu tiên (theo thứ tự trong
// rules.json) thỏa điều kiện. Không có AI: chỉ so khớp từ.

import (
	"encoding/base64"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// maxContextLen is the longest context accepted (api.md §17.2).
const maxContextLen = 512

// chatbotContext is what the next message needs from this one. It travels through
// the client as an opaque string; the server keeps no conversation.
type chatbotContext struct {
	Pokemon int64  `json:"p,omitempty"` // Pokémon talked about last
	Pending string `json:"i,omitempty"` // intent waiting for a Pokémon
	Stat    string `json:"s,omitempty"` // of the pending intent
	Type    string `json:"y,omitempty"` // of the pending intent
}

func (c chatbotContext) encode() string {
	if c == (chatbotContext{}) {
		return ""
	}
	b, err := json.Marshal(c)
	if err != nil {
		return "" // cannot happen: strings and an int
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// decodeContext ignores anything it did not write itself (api.md §17.2).
func (r *ruleSet) decodeContext(s string, x *index) chatbotContext {
	var c chatbotContext
	if s == "" || len(s) > maxContextLen {
		return chatbotContext{}
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || json.Unmarshal(b, &c) != nil {
		return chatbotContext{}
	}
	if _, ok := x.byID[c.Pokemon]; !ok {
		c.Pokemon = 0
	}
	if !slices.Contains(statKeys, c.Stat) {
		c.Stat = ""
	}
	if !slices.Contains(typeKeys, c.Type) {
		c.Type = ""
	}
	// Only a question that was really waiting for a Pokémon, with all it needs.
	if in := r.intents[c.Pending]; in == nil || in.Needs["pokemon"] == 0 ||
		(in.Needs["stat"] > 0 && c.Stat == "") || (in.Needs["type"] > 0 && c.Type == "") {
		c.Pending = ""
	}
	return c
}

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

// entities is what a question mentions.
type entities struct {
	pokemon     []int64 // distinct, in the order written
	typ         string
	stat        string
	superlative string
	fuzzy       bool // at least one name was guessed from a typo
}

// question is a normalised sentence and what was found in it.
type question struct {
	words []token
	// hidden marks words used by a name or a superlative: patterns skip them.
	hidden []bool
	entities
}

func (r *ruleSet) read(text string, x *index) question {
	q := question{words: expand(tokenize(text), r.file.Shortcuts)}
	used := make([]bool, len(q.words))
	q.hidden = make([]bool, len(q.words))
	found := make([]int64, len(q.words)) // id of the name starting at a word
	take := func(from, n int, id int64) {
		for i := from; i < from+n; i++ {
			used[i], q.hidden[i] = true, true
		}
		found[from] = id
	}
	q.matchNames(x, used, take)
	q.matchNumbers(r, x, used, take)
	q.matchTypos(r, x, used, take)
	for _, id := range found {
		if id != 0 && !slices.Contains(q.pokemon, id) {
			q.pokemon = append(q.pokemon, id)
		}
	}
	// Superlative before stat: "tan cong cao nhat" is not the stat "tan cong".
	q.superlative = q.match(r.superlatives, used, q.hidden)
	q.typ = q.match(r.types, used, nil)
	q.stat = q.match(r.stats, used, nil)
	return q
}

// match marks every occurrence of the phrases as used and returns the key of
// the longest, then leftmost one.
func (q *question) match(list []keyPhrase, used, hidden []bool) string {
	key := ""
	for _, kp := range list {
		for i := range q.words {
			if !kp.p.at(q.words, i, used, true) || (kp.prefixed && ambiguousType(q.words, i+len(kp.p))) {
				continue
			}
			for j := i; j < i+len(kp.p); j++ {
				used[j] = true
				if hidden != nil {
					hidden[j] = true
				}
			}
			if key == "" {
				key = kp.key
			}
		}
	}
	return key
}

// ambiguousType: "he la gi" typed without diacritics is "which type", not the
// grass type ("lá").
func ambiguousType(ts []token, next int) bool {
	last := ts[next-1]
	return last.marks == "" && (last.s == "la" || last.s == "co") && next < len(ts) && (ts[next].s == "gi" || ts[next].s == "nao")
}

// nameWord reports whether a word may be part of a Pokémon name. Names have no
// Vietnamese diacritics; long words are forgiven ("Flabébé").
func nameWord(t token) bool { return t.marks == "" || len(t.s) >= 6 }

func (q *question) matchNames(x *index, used []bool, take func(int, int, int64)) {
	// Longest names first over the whole sentence.
	for n := min(x.maxWords, len(q.words)); n > 0; n-- {
		var b strings.Builder
		for i := 0; i+n <= len(q.words); i++ {
			b.Reset()
			ok := true
			for j := i; j < i+n; j++ {
				// Only the first word: "nidoran đực" is an alias.
				if used[j] || (j == i && !nameWord(q.words[j])) {
					ok = false
					break
				}
				if j > i {
					b.WriteByte(' ')
				}
				b.WriteString(q.words[j].s)
			}
			if !ok {
				continue
			}
			if id, found := x.names[b.String()]; found {
				take(i, n, id)
			}
		}
	}
}

// matchNumbers reads "pokemon so 25".
func (q *question) matchNumbers(r *ruleSet, x *index, used []bool, take func(int, int, int64)) {
	for _, p := range r.numberPrefixes {
		for i := range q.words {
			n := i + len(p)
			if n >= len(q.words) || used[n] || !p.at(q.words, i, used, false) {
				continue
			}
			id, err := strconv.ParseInt(q.words[n].s, 10, 64)
			if err != nil {
				continue
			}
			if _, ok := x.byID[id]; ok {
				take(n, 1, id)
			}
		}
	}
}

// A Vietnamese syllable typed without diacritics. No such word is read as a
// misspelled name.
var syllableRe = regexp.MustCompile(`^(ngh|ng|nh|ch|gh|gi|kh|ph|th|tr|qu|[bcdghklmnpqrstvx])?[aeiouy]{1,3}(ch|ng|nh|[cmnpt])?$`)

func (q *question) matchTypos(r *ruleSet, x *index, used []bool, take func(int, int, int64)) {
	fz := r.file.Engine.Fuzzy
	for i, t := range q.words {
		if used[i] || t.marks != "" || len(t.s) < fz.MinLength || r.vocabulary[t.s] || syllableRe.MatchString(t.s) ||
			strings.ContainsAny(t.s, "0123456789") {
			continue
		}
		// Every name starts with the same letter; the closest wins, then the
		// lowest id (the list is in id order).
		best, bestID := fz.MaxDistance.Long+1, int64(0)
		for _, c := range x.fuzzy[t.s[0]] {
			if len(c.name) < fz.MinLength || abs(len(c.name)-len(t.s)) >= best {
				continue
			}
			// How much may differ depends on the shorter of the two: "meeting"
			// is not a typo of "metang".
			limit := fz.MaxDistance.Short
			if min(len(c.name), len(t.s)) >= 7 {
				limit = fz.MaxDistance.Long
			}
			if d := distance(t.s, c.name); d <= limit && d < best {
				best, bestID = d, c.id
			}
		}
		if bestID != 0 {
			take(i, 1, bestID)
			q.fuzzy = true
		}
	}
}

func abs(n int) int { return max(n, -n) }

// distance is the edit distance where swapping two neighbours counts as one
// (optimal string alignment). Both strings are ASCII.
func distance(a, b string) int {
	const size = 48
	if len(a) >= size || len(b) >= size {
		return size
	}
	var prev2, prev, cur [size]int // every index is <= len(b) < size
	for j := range len(b) + 1 {
		prev[j] = j //nolint:gosec // bounded above
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				cur[j] = min(cur[j], prev2[j-2]+1) //nolint:gosec // j >= 2 here
			}
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return prev[len(b)]
}

// has returns the first of the phrases found outside hidden words.
func (q *question) has(list []phrase) (string, bool) {
	for _, p := range list {
		for i := range q.words {
			if p.at(q.words, i, q.hidden, false) {
				words := make([]string, len(p))
				for j, t := range p {
					words[j] = t.s
				}
				return strings.Join(words, " "), true
			}
		}
	}
	return "", false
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
