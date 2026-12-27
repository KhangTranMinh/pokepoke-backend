// Package feature_test looks at the folders of internal/feature: features lie in groups, never side by side.
package feature_test

import (
	"os"
	"slices"
	"testing"
)

// In no group: pokemon is the data most features read, chatbot is meant to grow (AI).
var groups = []string{"crm", "explore", "money", "release", "user"}

func TestStructure_FeaturesLieInGroups(t *testing.T) {
	want := slices.Sorted(slices.Values(append([]string{"chatbot", "pokemon", "structure_test.go"}, groups...)))
	if got := names(t, "."); !slices.Equal(got, want) {
		t.Errorf("internal/feature holds %v, want %v: a new feature goes to <group>/<name>/ (internal/README.md)", got, want)
	}
	for _, g := range groups {
		entries, err := os.ReadDir(g)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if !e.IsDir() {
				t.Errorf("%s/%s: a group holds only the folders of its features", g, e.Name())
			}
		}
	}
}

func names(t *testing.T, dir string) (out []string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}
