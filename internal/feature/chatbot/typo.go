package chatbot

// Đoán tên Pokémon gõ sai.

import (
	"regexp"
	"strings"
)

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
