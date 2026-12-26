package remote

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/git"
)

// Odin creates a repository on this machine only: never on GitHub, nor on any other host.

func TestANewRepositoryIsOnThisMachineOnly(t *testing.T) {
	_, parent := gallery(t)
	if err := NewLocal(parent).Create(ctx, blog()); err != nil {
		t.Fatal(err)
	}
	if url, err := git.Run(ctx, parent.Dir, "config", "-f", ".gitmodules", "submodule.repos/blog.url"); err != nil || url != "./repos/blog" {
		t.Errorf("the project records the leaf at %q, %v; want the path in the project", url, err)
	}
	if remotes, err := git.Run(ctx, filepath.Join(parent.Dir, "repos", "blog"), "remote"); err != nil || remotes != "" {
		t.Errorf("the leaf has the remotes %q, %v; want none", remotes, err)
	}
}

// This package holds the one remote there is, and no code of Odin starts the command of a host.
func TestOdinHasNoRemoteOfAHost(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if n := e.Name(); strings.HasSuffix(n, ".go") && !strings.HasSuffix(n, "_test.go") && n != "local.go" {
			t.Errorf("%s: a new remote? Only a person decides that Odin creates repositories elsewhere", n)
		}
	}
	found := map[string]int{}
	files := 0
	for _, dir := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			files++
			src, err := os.ReadFile(p)
			for _, place := range waysOut(t, strings.TrimPrefix(filepath.ToSlash(p), "../../"), string(src)) {
				found[place]++
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, fault := range newWaysOut(found) {
		t.Error(fault)
	}
	if files < 100 {
		t.Errorf("only %d files were looked at", files)
	}
}

// waysOutKnown is all of Odin that has to do with a push, and how often. One function pushes, git.PushAsOperator, for ygg run push
// alone, which a person runs (change run-copy-and-single-repository, R17): Push.one calls it, on a Push that OpenPush gave to runPush.
// A new line here is a new way to push, which a person decides. In internal/delivery, whose code can go past OpenPush and its checks, each
// place that makes a Push, or names its Do or its one, is on the list too.
//
// The test does not see a command that is put together at run time, such as "pu" + "sh" or the words of a printed command, nor a local
// name that hides the package shell, so that shell.Line is another function.
var waysOutKnown = map[string]int{
	"internal/git/operator.go, PushAsOperator: declares PushAsOperator": 1,
	`internal/git/operator.go, PushAsOperator: "push"`:                  1, // the push
	"internal/git/operator.go, PushAsOperator: a string with git push":  1, // its error
	"internal/delivery/push.go, one: calls PushAsOperator":              1,
	"internal/delivery/push.go, OpenPush: declares OpenPush":            1,
	"internal/delivery/push.go, OpenPush: makes Push":                   1,
	"internal/delivery/push.go, Do: names one":                          1,
	"internal/cli/push.go, runPush: calls OpenPush":                     1,
	"internal/cli/push.go, runPush: declares runPush":                   1,
	"internal/cli/groups.go, runGroup: names runPush":                   1,
	`internal/cli/groups.go, runGroup: "push" for c.runPush`:            1, // the name of the command
	`internal/delivery/push.go, byHand: "push" to shell.Line`:           1, // printed for a person, as the next one
	`internal/delivery/push.go, one: "push" to shell.Line`:              1,
	`internal/runcopy/push.go, pushes: "push" to filepath.Join`:         1, // the name of a folder
}

// newWaysOut is what differs between found and waysOutKnown.
func newWaysOut(found map[string]int) (faults []string) {
	for place, n := range found {
		if want := waysOutKnown[place]; n != want {
			faults = append(faults, fmt.Sprintf("%s: %d time(s), want %d", place, n, want))
		}
	}
	for place, want := range waysOutKnown {
		if found[place] == 0 {
			faults = append(faults, fmt.Sprintf("%s: not there, want %d", place, want))
		}
	}
	return faults
}

// waysOut lists each place in the file src, by its function, that names a function of the push, called or not, or that has a string,
// in either kind of quotes, with which git or a host is told to push. What a comment says counts only for the words of a host.
func waysOut(t *testing.T, path, src string) (places []string) {
	t.Helper()
	for _, word := range []string{`"gh"`, "`gh`", `"glab"`, "`glab`", "api.github.com"} {
		for range strings.Count(src, word) {
			places = append(places, path+": "+word)
		}
	}
	file, err := parser.ParseFile(token.NewFileSet(), path, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, decl := range file.Decls {
		in := "no function"
		if f, ok := decl.(*ast.FuncDecl); ok {
			in = f.Name.Name
		}
		place := func(what string) { places = append(places, path+", "+in+": "+what) }
		var above []ast.Node
		ast.Inspect(decl, func(n ast.Node) bool {
			if n == nil {
				above = above[:len(above)-1]
				return true
			}
			above = append(above, n)
			parent := func(i int) ast.Node { return above[max(0, len(above)-1-i)] }
			switch n := n.(type) {
			case *ast.Ident:
				if strings.HasPrefix(path, "internal/delivery/") {
					switch by := parent(1).(type) {
					case *ast.SelectorExpr:
						if by.Sel == n && (n.Name == "one" || n.Name == "Do") {
							place("names " + n.Name)
						}
					case *ast.StarExpr: // a pointer to one that was made
					case *ast.TypeSpec:
						if by.Name != n && n.Name == "Push" {
							place("makes Push") // under another name
						}
					default:
						if n.Name == "Push" {
							place("makes Push")
						}
					}
				}
				if n.Name != "PushAsOperator" && n.Name != "OpenPush" && n.Name != "runPush" {
					break
				}
				named, by := ast.Node(n), parent(1)
				if sel, ok := by.(*ast.SelectorExpr); ok {
					named, by = sel, parent(2)
				}
				what := "names "
				switch by := by.(type) {
				case *ast.FuncDecl:
					what = "declares "
				case *ast.CallExpr:
					if by.Fun == named {
						what = "calls "
					}
				}
				place(what + n.Name)
			case *ast.BasicLit:
				if n.Kind != token.STRING {
					break
				}
				text, err := strconv.Unquote(n.Value)
				if err != nil {
					t.Fatal(err)
				}
				for _, word := range []string{"send-pack", "remote-http", "git push", `"push"`} {
					if strings.Contains(text, word) {
						place("a string with " + word)
					}
				}
				if text != "push" {
					break
				}
				what := `"push"`
				switch by := parent(1).(type) {
				case *ast.CallExpr:
					what += " to " + types.ExprString(by.Fun)
				case *ast.KeyValueExpr:
					what += " for " + types.ExprString(by.Value)
				}
				place(what)
			}
			return true
		})
	}
	return places
}

// Each of these is a way to push past what a person decided, planted in Odin's own files.
func TestANewWayToPushIsSeen(t *testing.T) {
	const push, command, rm = "internal/delivery/push.go", "internal/cli/push.go", "internal/cli/run_clean.go"
	printed := `shell.Line("git", "--git-dir="+e.GitDir, "push", remote, `
	for name, c := range map[string]struct{ file, old, new string }{
		"the function as a value":          {push, "", "var goes = git.PushAsOperator"},
		"the function in its own caller":   {push, "p := git.OperatorPush{", "goes := git.PushAsOperator\n\t_ = goes\n\tp := git.OperatorPush{"},
		"a second call in its own caller":  {push, "p := git.OperatorPush{", "_ = git.PushAsOperator(ctx, git.OperatorPush{}, nil)\n\tp := git.OperatorPush{"},
		"a call by another function":       {push, "", "func other() { _ = git.PushAsOperator(nil, git.OperatorPush{}, nil) }"},
		"a push that was not opened":       {push, "", "func other(e *entry) { u := &Push{}; _, _ = u.Do(nil, nil, nil) }"},
		"one repository of a push":         {push, "", "func (u *Push) other(e *entry) { _, _ = u.one(nil, e, PushLine{}, nil, nil) }"},
		"a push that is made empty":        {push, "", "func other() *Push { return new(Push) }"},
		"the opening as a value":           {command, "", "var opens = delivery.OpenPush"},
		"the command by another command":   {rm, "", "func (c *command) other() int { return c.runPush(nil) }"},
		"a printed command that is run":    {push, printed, `git.Run(nil, "", "--git-dir="+e.GitDir, "push", remote, `},
		"a push in the other quotes":       {rm, "", "func other() { _, _ = git.Run(nil, \"\", `push`) }"},
		"a push in a list":                 {rm, "", `var other = []string{"push"}`},
		"what git pushes with":             {rm, "", `func other() { _, _ = git.Run(nil, "", "send-pack") }`},
		"what git pushes with over https":  {rm, "", "func other() { _, _ = git.Run(nil, \"\", `remote-https`) }"},
		"a push by a shell":                {rm, "", `var other = "cd x && git push"`},
		"a push in a text":                 {rm, "", "var other = `[\"push\"]`"},
		"the command of a host":            {rm, "", `var other = "gh"`},
		"another command of a host":        {rm, "", "var other = `glab`"},
		"the address of a host":            {rm, "", `var other = "https://api.github.com/x"`},
		"a push under another name of git": {"internal/git/git.go", "", `func other() { _, _ = Run(nil, "", "push") }`},
	} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile("../../" + c.file)
			if err != nil {
				t.Fatal(err)
			}
			src := string(data)
			planted := src + "\n" + c.new + "\n"
			if c.old != "" {
				if strings.Count(src, c.old) != 1 {
					t.Fatalf("%s holds %q %d times", c.file, c.old, strings.Count(src, c.old))
				}
				planted = strings.Replace(src, c.old, c.new, 1)
			}
			before, after := waysOut(t, c.file, src), waysOut(t, c.file, planted)
			if slices.Equal(before, after) {
				t.Errorf("the plant is not seen: %q", after)
			}
		})
	}
}
