package search

import "testing"

var sample = NewIndex([]Entry{
	{1, "Bulbasaur", 0}, {4, "charmander", 1}, {6, "charizard", 2}, {25, "pikachu", 3},
	{26, "raichu", 4}, {172, "pichu", 5}, {10080, "pikachu-rock-star", 6}, {133, "eevee", 7},
})

func ids(h []Hit) []int64 {
	var out []int64
	for _, x := range h {
		out = append(out, x.ID)
	}
	return out
}

func TestSearchTable(t *testing.T) {
	for _, tc := range []struct {
		q     string
		first int64
		has   []int64
	}{
		{"pikachu", 25, []int64{25, 10080}}, // exact beats prefix
		{"pika", 25, []int64{25, 10080}},    // prefix
		{"chu", 25, []int64{26, 172, 25}},   // contains, by position
		{"pikahcu", 25, nil},                // transposition
		{"charzard", 6, nil},                // missing letter
		{"bulbsaur", 1, nil},                // missing letter
		{"25", 25, []int64{25}},             // by id
		{"eve", 133, nil},                   // prefix
		{"pikachu-rock-star", 10080, []int64{10080}},
	} {
		got := ids(sample.Search(tc.q, 20))
		if len(got) == 0 || got[0] != tc.first {
			t.Errorf("%q: got %v, want first %d", tc.q, got, tc.first)
		}
		for _, w := range tc.has {
			found := false
			for _, g := range got {
				found = found || g == w
			}
			if !found {
				t.Errorf("%q: %v missing %d", tc.q, got, w)
			}
		}
	}
}

func TestSearchNoMatchAndLimitAndTies(t *testing.T) {
	if h := sample.Search("zzzzzzzz", 20); len(h) != 0 {
		t.Fatalf("%v", h)
	}
	if h := sample.Search("chu", 2); len(h) != 2 || h[0].ID != 25 || h[1].ID != 26 {
		t.Fatalf("%v", h)
	}
	if h := sample.Search("1", 20); h[0].ID != 1 { // id match first even though other ids / names contain 1? none, id 1 only
		t.Fatalf("%v", h)
	}
	if sample.Len() != 8 {
		t.Fatal(sample.Len())
	}
}

func TestShortQueriesDoNotUseEditDistance(t *testing.T) {
	if h := sample.Search("pik", 20); len(h) == 0 { // prefix still works
		t.Fatal("prefix")
	}
	// "xyz" (len 3) must not fuzzy-match anything via Levenshtein
	if h := sample.Search("eev", 20); h[0].ID != 133 {
		t.Fatal(h)
	}
	if h := sample.Search("ab", 20); len(h) != 0 {
		t.Fatalf("%v", h)
	}
}

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{" PikaChu ": "pikachu", "Mr. Mime": "mrmime", "ho-oh!": "ho-oh", "25": "25"} {
		if got, ok := Normalize(in); !ok || got != want {
			t.Errorf("%q -> %q %v", in, got, ok)
		}
	}
	for _, bad := range []string{"", "   ", "!!!", "ピカチュウ", string(make([]byte, 0)) + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"} {
		if _, ok := Normalize(bad); ok {
			t.Errorf("%q should be rejected", bad)
		}
	}
}

func TestDistances(t *testing.T) {
	if levenshtein("", "abc") != 3 || levenshtein("kitten", "sitting") != 3 || levenshtein("a", "") != 1 {
		t.Fatal("levenshtein")
	}
	if jaroWinkler("", "a") != 0 || jaroWinkler("abc", "xyz") != 0 || jaroWinkler("same", "same") != 1 {
		t.Fatal("jw basics")
	}
	if jaroWinkler("martha", "marhta") < 0.96 { // textbook value 0.961
		t.Fatal("jw martha")
	}
}
