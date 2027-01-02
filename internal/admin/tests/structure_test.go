// Package tests_test holds the tests that look across the whole dashboard.
package tests_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/menu"
)

const (
	module   = "github.com/KhangTranMinh/pokepoke-backend/"
	adminPkg = module + "internal/admin"
	pagesPkg = adminPkg + "/pages/"
)

// menuFolders are the folders the menu asks for: <area>/<page>.
func menuFolders() []string {
	var out []string
	for _, area := range menu.Areas() {
		for _, item := range area.Items {
			out = append(out, area.Dir()+"/"+item.Dir)
		}
	}
	slices.Sort(out)
	return out
}

// goFiles are the Go files under dir, with slashes.
func goFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".go") {
			out = append(out, filepath.ToSlash(p))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func importsOf(t *testing.T, file string) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, spec := range f.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

func TestStructure_EveryPageFolderIsInTheMenuUnderItsArea(t *testing.T) {
	var folders []string
	for _, f := range goFiles(t, "../pages") {
		rel := strings.TrimPrefix(f, "../pages/")
		// The sign-in, the list of the areas and the staff accounts belong to no area.
		if slices.Contains([]string{"home", "login", "staff"}, path.Dir(rel)) {
			continue
		}
		if strings.Count(rel, "/") != 2 {
			t.Errorf("%s: a page file lives in pages/<area>/<page>/", f)
			continue
		}
		folders = append(folders, path.Dir(rel))
	}
	slices.Sort(folders)
	folders = slices.Compact(folders)
	if want := menuFolders(); !slices.Equal(folders, want) {
		t.Errorf("folders under pages/ = %v\nthe menu asks for %v", folders, want)
	}
}

func TestStructure_HTMLLiesOnlyInPagesAndSharedUI(t *testing.T) {
	err := filepath.WalkDir("..", func(p string, _ fs.DirEntry, err error) error {
		p = filepath.ToSlash(p)
		if err == nil && strings.HasSuffix(p, ".html") && !strings.HasPrefix(p, "../pages/") && !strings.HasPrefix(p, "../sharedui/") {
			t.Errorf("%s: a page goes to pages/", p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestStructure_OnlyTheWiringLiesBesideAdminGo(t *testing.T) {
	files, err := filepath.Glob("../*")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range files {
		names = append(names, filepath.Base(f))
	}
	want := []string{"admin.go", "admin_test.go", "auth", "pages", "sharedui", "tests", "testsupport"}
	if !slices.Equal(names, want) {
		t.Errorf("internal/admin holds %v, want %v: a page goes to pages/<area>/<page>/", names, want)
	}
}

func TestStructure_OnlyTheScreenLiesInTheRootOfUI(t *testing.T) {
	files, err := filepath.Glob("../sharedui/*")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range files {
		names = append(names, filepath.Base(f))
	}
	want := []string{"form", "format", "funcs.go", "identity.go", "menu", "screen.go", "site.go", "static", "table", "templates", "widget"}
	if !slices.Equal(names, want) {
		t.Errorf("internal/admin/sharedui holds %v, want %v: what pages put on a screen goes to the folder of its kind", names, want)
	}
}

func TestStructure_WhoMayImportWhom(t *testing.T) {
	for _, f := range goFiles(t, "../..") {
		rel := strings.TrimPrefix(f, "../../")
		test := strings.HasSuffix(f, "_test.go")
		support := strings.HasPrefix(rel, "admin/testsupport/")
		page := ""
		if p, ok := strings.CutPrefix(rel, "admin/pages/"); ok {
			page = path.Dir(p)
		}
		for _, imp := range importsOf(t, f) {
			if strings.HasPrefix(imp, adminPkg+"/testsupport/") && !test && !support {
				t.Errorf("%s: only tests may import testsupport", rel)
			}
			if test {
				continue
			}
			if other, ok := strings.CutPrefix(imp, pagesPkg); ok && page != "" && other != page {
				t.Errorf("%s: a page does not import another page (%s)", rel, other)
			}
			if strings.HasPrefix(rel, "admin/sharedui/") && strings.HasPrefix(imp, adminPkg) && !strings.HasPrefix(imp, adminPkg+"/sharedui/") {
				t.Errorf("%s: sharedui knows nothing of the rest of the dashboard, its folders nothing of sharedui itself (%s)", rel, imp)
			}
			if strings.HasPrefix(rel, "admin/auth/") && strings.HasPrefix(imp, pagesPkg) {
				t.Errorf("%s: auth knows no page (%s)", rel, imp)
			}
			if strings.HasPrefix(rel, "platform/monitor/") &&
				(strings.HasPrefix(imp, adminPkg) || strings.HasPrefix(imp, module+"internal/feature/")) {
				t.Errorf("%s: the collectors import neither the dashboard nor a feature (%s)", rel, imp)
			}
		}
	}
}
