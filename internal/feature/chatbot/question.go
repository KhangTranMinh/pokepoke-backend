package chatbot

// Đọc câu hỏi: tìm Pokémon, hệ, chỉ số, "... nhất" trong câu. Không có AI: chỉ so khớp từ.

import (
	"slices"
	"strconv"
	"strings"
)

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
