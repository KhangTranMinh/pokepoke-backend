// Package search is the in-memory fuzzy index over Pokémon names
// (docs/design.md §6). ~1,300 entries are scanned per query, well under 1 ms.
package search

// Tìm gần đúng, ví dụ "pikahcu" vẫn ra pikachu. Chỉ ~1.300 tên nên duyệt hết trong RAM, không cần search engine.
// Điểm: đúng id > đúng tên > bắt đầu bằng > chứa > gõ sai chút ít.

import (
	"sort"
	"strconv"
	"strings"
)

// Query length bounds after normalisation (api.md §3.3).
const (
	MinQueryLen = 1
	MaxQueryLen = 50
)

// Score tiers (design.md §6). The fuzzy tier stays below "contains".
const (
	scoreID       = 2.0
	scoreExact    = 1.0
	scorePrefix   = 0.9
	scoreContains = 0.8
	jwThreshold   = 0.85
	// minLevLen is the shortest query for which edit distance is used.
	minLevLen = 4
	maxLevDis = 2
)

// Entry is one searchable Pokémon.
type Entry struct {
	ID       int64
	Name     string
	Position int // catalog order, the tie-breaker
}

// Hit is one result.
type Hit struct {
	ID    int64
	Score float64
}

// Index is immutable once built; swap a new one in to update (atomic.Pointer).
type Index struct{ entries []Entry }

// NewIndex builds an index; names are lowercased.
func NewIndex(entries []Entry) *Index {
	es := make([]Entry, len(entries))
	for i, e := range entries {
		e.Name = strings.ToLower(e.Name)
		es[i] = e
	}
	return &Index{entries: es}
}

// Len is the number of entries.
func (x *Index) Len() int { return len(x.entries) }

// Normalize trims, lowercases and keeps only [a-z0-9-]. ok is false when the
// result is not 1..50 characters.
func Normalize(q string) (norm string, ok bool) {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(q)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		}
	}
	norm = b.String()
	return norm, len(norm) >= MinQueryLen && len(norm) <= MaxQueryLen
}

// Search returns up to limit hits for an already normalised query, best
// first; equal scores are ordered by catalog position.
func (x *Index) Search(q string, limit int) []Hit {
	id, numeric := int64(0), false
	if n, err := strconv.ParseInt(q, 10, 64); err == nil {
		id, numeric = n, true
	}
	type scored struct {
		Entry
		score float64
	}
	var found []scored
	for _, e := range x.entries {
		s := 0.0
		if numeric && e.ID == id {
			s = scoreID
		} else {
			s = nameScore(q, e.Name)
		}
		if s > 0 {
			found = append(found, scored{e, s})
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].score != found[j].score {
			return found[i].score > found[j].score
		}
		return found[i].Position < found[j].Position
	})
	if len(found) > limit {
		found = found[:limit]
	}
	hits := make([]Hit, len(found))
	for i, f := range found {
		hits[i] = Hit{ID: f.ID, Score: f.score}
	}
	return hits
}

func nameScore(q, name string) float64 {
	switch {
	case q == name:
		return scoreExact
	case strings.HasPrefix(name, q):
		return scorePrefix
	case strings.Contains(name, q):
		return scoreContains
	}
	best := 0.0
	if jw := jaroWinkler(q, name); jw >= jwThreshold {
		best = 0.5 + (jw - jwThreshold) // 0.50 .. 0.65
	}
	if len(q) >= minLevLen {
		if d := levenshtein(q, name); d <= maxLevDis {
			best = max(best, 0.65-0.05*float64(d)) // 0.65, 0.60, 0.55
		}
	}
	return best
}

// Số ký tự phải thêm / bớt / thay để biến a thành b. Dùng cho lỗi gõ.
func levenshtein(a, b string) int {
	if len(a) == 0 || len(b) == 0 {
		return max(len(a), len(b))
	}
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// Độ giống nhau 0..1, cộng điểm nếu trùng những ký tự đầu. Bắt tốt lỗi đảo chữ. Có thể đọc như hộp đen.
func jaroWinkler(a, b string) float64 {
	j := jaro(a, b)
	if j == 0 {
		return 0
	}
	l := 0
	for l < len(a) && l < len(b) && l < 4 && a[l] == b[l] {
		l++
	}
	return j + float64(l)*0.1*(1-j)
}

func jaro(a, b string) float64 {
	if a == b {
		return 1
	}
	la, lb := len(a), len(b)
	if la == 0 || lb == 0 {
		return 0
	}
	window := max(max(la, lb)/2-1, 0)
	ma, mb := make([]bool, la), make([]bool, lb)
	matches := 0
	for i := 0; i < la; i++ {
		for j := max(0, i-window); j < min(lb, i+window+1); j++ {
			if mb[j] || a[i] != b[j] {
				continue
			}
			ma[i], mb[j] = true, true
			matches++
			break
		}
	}
	if matches == 0 {
		return 0
	}
	trans, k := 0, 0
	for i := 0; i < la; i++ {
		if !ma[i] {
			continue
		}
		for !mb[k] {
			k++
		}
		if a[i] != b[k] {
			trans++
		}
		k++
	}
	m := float64(matches)
	return (m/float64(la) + m/float64(lb) + (m-float64(trans)/2)/m) / 3
}
