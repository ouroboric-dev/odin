package testguard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// engine.Stepped is exported so that the tests of another package can hold a run at a step. Nothing but a test sets it:
// no file of the program assigns it or takes its address.
func TestOnlyATestSetsTheStepOfTheEngine(t *testing.T) {
	t.Parallel()
	fset := token.NewFileSet()
	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		own := f.Name.Name == "engine"
		is := func(e ast.Expr) bool {
			switch e := ast.Unparen(e).(type) {
			case *ast.Ident:
				return own && e.Name == "Stepped"
			case *ast.SelectorExpr:
				x, ok := e.X.(*ast.Ident)
				return ok && x.Name == "engine" && e.Sel.Name == "Stepped"
			}
			return false
		}
		ast.Inspect(f, func(n ast.Node) bool {
			var set []ast.Expr
			switch n := n.(type) {
			case *ast.AssignStmt:
				set = n.Lhs
			case *ast.UnaryExpr:
				if n.Op == token.AND {
					set = []ast.Expr{n.X}
				}
			}
			for _, e := range set {
				if is(e) {
					t.Errorf("%s: a file that is no test sets engine.Stepped", fset.Position(e.Pos()))
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
