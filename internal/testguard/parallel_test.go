// Package testguard holds a check over the test files of the slow packages: each top-level test
// runs in parallel, or says in a "// serial:" comment on the line above why it can't. CI's runner
// is slow, and the engine and cli suites took longer than go test's ten minutes when run one by one.
package testguard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

func TestEveryTopLevelTestInTheSlowPackagesRunsInParallelOrSaysWhyNot(t *testing.T) {
	t.Parallel()
	for _, dir := range []string{"../engine", "../cli", "../run"} {
		fset := token.NewFileSet()
		pkgs, err := parser.ParseDir(fset, dir, func(fi os.FileInfo) bool { return strings.HasSuffix(fi.Name(), "_test.go") }, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range pkgs {
			for _, f := range p.Files {
				for _, d := range f.Decls {
					fd, ok := d.(*ast.FuncDecl)
					if !ok || fd.Recv != nil || fd.Body == nil || !isTest(fd) {
						continue
					}
					if startsParallel(fd) || serialComment(fd) {
						continue
					}
					t.Errorf("%s: %s neither calls t.Parallel() first nor has a // serial: comment above it", fset.Position(fd.Pos()), fd.Name.Name)
				}
			}
		}
	}
}

func isTest(fd *ast.FuncDecl) bool {
	if !strings.HasPrefix(fd.Name.Name, "Test") || fd.Name.Name == "TestMain" || len(fd.Type.Params.List) != 1 {
		return false
	}
	star, ok := fd.Type.Params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "T"
}

func startsParallel(fd *ast.FuncDecl) bool {
	if len(fd.Body.List) == 0 {
		return false
	}
	es, ok := fd.Body.List[0].(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := es.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Parallel"
}

func serialComment(fd *ast.FuncDecl) bool {
	if fd.Doc == nil {
		return false
	}
	for _, c := range fd.Doc.List {
		if strings.HasPrefix(c.Text, "// serial:") {
			return true
		}
	}
	return false
}
