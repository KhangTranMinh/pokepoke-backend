package tests_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Tên hàm nói luôn nó có trong route hay không: get...Page = có người mở trang,
// post... = có người gửi form. Hàm phụ không được mang hai kiểu tên này.
var (
	getName     = regexp.MustCompile(`^get([A-Z]\w*)?Page$`)
	postName    = regexp.MustCompile(`^post[A-Z]\w*$`)
	handlerLike = regexp.MustCompile(`^(get|post)([A-Z]|$)`)
)

// routeNames reads the Go files of one folder: the functions named like a
// handler, and the methods given to handle(...) or mux.HandleFunc(...) with the
// HTTP method of their pattern.
func routeNames(t *testing.T, files []string) (named []string, routed map[string][]string) {
	t.Helper()
	routed = map[string][]string{}
	for _, file := range files {
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && handlerLike.MatchString(fn.Name.Name) {
				named = append(named, fn.Name.Name)
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 2 {
				return true
			}
			verb := patternVerb(call.Args[0])
			if verb == "" {
				return true
			}
			routed[verb] = append(routed[verb], handlerName(call.Args[1]))
			return true
		})
	}
	return named, routed
}

// patternVerb is the HTTP method a route pattern starts with; "" = not a pattern.
func patternVerb(e ast.Expr) string {
	for {
		b, ok := e.(*ast.BinaryExpr)
		if !ok {
			break
		}
		e = b.X
	}
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return ""
	}
	s, err := strconv.Unquote(lit.Value)
	if err != nil {
		return ""
	}
	verb, _, ok := strings.Cut(s, " ")
	if !ok || !slices.Contains([]string{"GET", "POST", "PUT", "PATCH", "DELETE"}, verb) {
		return ""
	}
	return verb
}

// handlerName is the method behind h.getPage, h.postEdit(true) or
// g.Secured(g.postLogin).
func handlerName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.SelectorExpr:
		return e.Sel.Name
	case *ast.CallExpr:
		if len(e.Args) == 1 {
			if inner := handlerName(e.Args[0]); inner != "" {
				return inner
			}
		}
		return handlerName(e.Fun)
	}
	return ""
}

func TestHandlers_ANameSaysWhetherItIsARoute(t *testing.T) {
	folders := map[string][]string{}
	for _, f := range slices.Concat(goFiles(t, "../pages"), goFiles(t, "../auth"), goFiles(t, "../staff/page")) {
		if !strings.HasSuffix(f, "_test.go") {
			folders[path.Dir(f)] = append(folders[path.Dir(f)], f)
		}
	}
	for dir, files := range folders {
		t.Run(strings.TrimPrefix(filepath.ToSlash(dir), "../"), func(t *testing.T) {
			named, routed := routeNames(t, files)
			var all []string
			for verb, names := range routed {
				want := postName
				if verb == "GET" {
					want = getName
				}
				for _, name := range names {
					if !want.MatchString(name) {
						t.Errorf("%s route handled by %q: name it get...Page (GET) or post... (others)", verb, name)
					}
				}
				all = append(all, names...)
			}
			if len(all) == 0 {
				t.Error("no route found")
			}
			if strings.HasPrefix(dir, "../pages/") && !slices.Contains(routed["GET"], "getPage") {
				t.Error("the page itself is getPage")
			}
			for _, name := range named {
				if !slices.Contains(all, name) {
					t.Errorf("%s is named like a route handler but no route calls it", name)
				}
			}
		})
	}
}
