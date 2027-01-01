package tests_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Trang admin -> service -> database. Trang được dùng kiểu dữ liệu như db.User, không được cầm *db.DB.
func TestLayers_ThePagesReachTheDatabaseOnlyThroughServices(t *testing.T) {
	for _, file := range goFiles(t, "..") {
		if strings.HasSuffix(file, "_test.go") || strings.HasPrefix(file, "../testsupport/") {
			continue
		}
		for _, imp := range importsOf(t, file) {
			if imp == "database/sql" || strings.HasPrefix(imp, module+"internal/platform/db/") {
				t.Errorf("%s imports %s: read and write through a service", file, imp)
			}
			if strings.HasPrefix(file, "../sharedui/") && strings.HasPrefix(imp, module+"internal/feature/") {
				t.Errorf("%s imports %s: what all pages share knows no feature", file, imp)
			}
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "db" && (sel.Sel.Name == "DB" || sel.Sel.Name == "Open") {
					t.Errorf("%s uses db.%s: read and write through a service", file, sel.Sel.Name)
				}
			}
			return true
		})
	}
}

// *db.DB có đủ hàm của nhiều interface, nên phải kiểm cả thứ được truyền vào.
func TestLayers_TheDatabaseIsNotHandedToTheDashboard(t *testing.T) {
	cfg := reflect.ValueOf(server.NewEnv(t).Cfg)
	for i := range cfg.NumField() {
		if f := cfg.Field(i); f.Kind() == reflect.Interface && f.Elem().Type() == reflect.TypeFor[*db.DB]() {
			t.Errorf("admin.Config.%s is the database itself: give it a service", cfg.Type().Field(i).Name)
		}
	}
}
