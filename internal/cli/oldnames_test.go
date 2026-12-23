package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var (
	oldTopLevelRe  = regexp.MustCompile(`\bygg\s+(starter|pin|deps|resume|approve|reject|retry|review|grade|score|record|report|status|metrics|board|workspace)\b`)
	oldRunsRmRe    = regexp.MustCompile(`\bygg\s+runs\s+rm\b`)
	oldDashboardRe = regexp.MustCompile(`\bygg\s+dashboard\b`)
	dashboardSubRe = regexp.MustCompile(`^\s+(serve|url|rotate-key|workspace|help|--help|-h)\b`)
)

// oldCommandIn returns the first old command name in text, or "".
func oldCommandIn(text string) string {
	if m := oldTopLevelRe.FindString(text); m != "" {
		return m
	}
	if m := oldRunsRmRe.FindString(text); m != "" {
		return m
	}
	for _, loc := range oldDashboardRe.FindAllStringIndex(text, -1) {
		if !dashboardSubRe.MatchString(text[loc[1]:]) {
			return text[loc[0]:loc[1]]
		}
	}
	return ""
}

func TestOldCommandIn(t *testing.T) {
	t.Parallel()
	caught := []string{
		"ygg status r1", "ygg approve", "ygg runs rm r1", "ygg dashboard",
		"ygg dashboard --port 1", "ygg dashboard:",
	}
	for _, s := range caught {
		if oldCommandIn(s) == "" {
			t.Errorf("%q not caught", s)
		}
	}
	passed := []string{
		"ygg view status", "ygg run approve", "ygg runs rename", "ygg dashboard serve",
		"ygg dashboard  workspace add", "ygg dashboard --help", "ygg statuses",
		"ygg.workspace-list/v1",
	}
	for _, s := range passed {
		if m := oldCommandIn(s); m != "" {
			t.Errorf("%q wrongly caught as %q", s, m)
		}
	}
}

func TestNoTextNamesAnOldCommand(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	check := func(path, text string) {
		if m := oldCommandIn(text); m != "" {
			t.Errorf("%s holds %q", path, m)
		}
	}
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel := filepath.ToSlash(path)
			if d.IsDir() {
				if d.Name() == "testdata" || strings.Contains(rel+"/", ".impeccable/records/") {
					return filepath.SkipDir
				}
				return nil
			}
			name := d.Name()
			switch {
			case strings.HasSuffix(name, ".go"):
				f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ParseComments)
				if err != nil {
					t.Errorf("%s: %v", path, err)
					return nil
				}
				for _, cg := range f.Comments {
					check(path, cg.Text())
				}
				if strings.HasSuffix(name, "_test.go") {
					return nil
				}
				ast.Inspect(f, func(n ast.Node) bool {
					lit, ok := n.(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						return true
					}
					if s, err := strconv.Unquote(lit.Value); err == nil {
						check(path, s)
					}
					return true
				})
			case dir == "internal" && (strings.HasSuffix(name, ".html") || strings.HasSuffix(name, ".tmpl") || strings.HasSuffix(name, ".js")):
				b, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				check(path, string(b))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"README.md", "docs/architecture.md", "DESIGN.md", "PRODUCT.md"} {
		b, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			t.Fatal(err)
		}
		check(f, string(b))
	}
}
