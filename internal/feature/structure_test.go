// Package feature_test looks at the folders of internal/feature: features lie in groups, never side by side.
package feature_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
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

var (
	serviceMethod = regexp.MustCompile(`(?m)^func \(\w+ \*?Service\) `)
	// The entrances (http, job) may hold the methods only they call.
	serviceFile = regexp.MustCompile(`^(service(_\w+)?|http_\w+|(\w+_)?job)\.go$`)
)

// Tên file cho biết đâu là nghiệp vụ: hàm của Service chỉ nằm trong service.go, service_<việc>.go, hoặc đầu vào của nó.
func TestStructure_AFileNameSaysItHoldsTheService(t *testing.T) {
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		has, named := serviceMethod.Match(src), serviceFile.MatchString(d.Name())
		if has && !named {
			t.Errorf("%s holds methods of Service: name it service_<what>.go (internal/README.md)", p)
		}
		if strings.HasPrefix(d.Name(), "service_") && !has {
			t.Errorf("%s holds no method of Service: drop the service_ of its name", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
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
