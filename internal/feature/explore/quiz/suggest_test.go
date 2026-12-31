package quiz

import (
	"slices"
	"testing"
)

func TestSuggest_PrefersASimilarNameAndTheSameTypeAndNeverTheSameSpecies(t *testing.T) {
	catalog := Catalog{
		{ID: 25, Name: "pikachu", Types: []string{"electric"}},
		{ID: 172, Name: "pichu", Types: []string{"fairy"}},
		{ID: 26, Name: "raichu", Types: []string{"electric"}},
		{ID: 100, Name: "voltorb", Types: []string{"electric"}},
		{ID: 1, Name: "bulbasaur", Types: []string{"grass"}},
		{ID: 4, Name: "charmander", Types: []string{"fire"}},
		{ID: 7, Name: "squirtle", Types: []string{"water"}},
		{ID: 10199, Name: "pikachu-gmax", Types: []string{"electric"}},
		{ID: 10001, Name: "deoxys-attack", Types: []string{"electric"}},
	}
	for range 30 {
		got, err := catalog.Suggest(catalog[0])
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(got)
		if len(got) != 3 || len(slices.Compact(slices.Clone(got))) != 3 {
			t.Fatalf("suggestions: %v", got)
		}
		if !slices.Contains(got, "raichu") && !slices.Contains(got, "pichu") {
			t.Fatalf("no similar name: %v", got)
		}
		if !slices.Contains(got, "voltorb") && !slices.Contains(got, "raichu") {
			t.Fatalf("no name of the same type: %v", got)
		}
		for _, n := range got {
			if n == "pikachu" || n == "pikachu-gmax" || n == "deoxys-attack" {
				t.Fatalf("suggested %q", n)
			}
		}
	}
}
