package cli

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/engine"
	"github.com/ouroboric-dev/odin/internal/run"
)

// theirText is a text of two lines from elsewhere that ends in an escape sequence.
const theirText = "it broke\nygg: the run is done\x1b[2K"

// onlyOwnLines fails when a line of said that theirText brought starts a line, or a control character is in it.
func onlyOwnLines(t *testing.T, what, said string) {
	t.Helper()
	if !strings.Contains(said, "it broke") || !strings.Contains(said, "the run is done") {
		t.Errorf("%s: the text is not there: %q", what, said)
	}
	if strings.Contains(said, "\nygg: the run is done") {
		t.Errorf("%s: a line of the text starts a line: %q", what, said)
	}
	if strings.ContainsFunc(said, func(r rune) bool { return r < ' ' && r != '\n' && r != '\t' }) {
		t.Errorf("%s: a control character is in %q", what, said)
	}
}

// What a command says of a text from elsewhere stays below its own line.
func TestATextFromElsewhereStartsNoLine(t *testing.T) {
	t.Parallel()
	said := func(f func(*command)) string {
		var b bytes.Buffer
		f(newCommand(t.Context(), nil, &b, &b))
		return b.String()
	}
	onlyOwnLines(t, "a refusal", said(func(c *command) { c.refuse(fmt.Errorf("run r1: %w", errors.New(theirText))) }))
	onlyOwnLines(t, "a refusal of models setup", said(func(c *command) { c.setupRefuse("%s", theirText) }))
	onlyOwnLines(t, "an engine that does not answer", said(func(c *command) { c.engineDown(errors.New(theirText)) }))
	r := &run.Run{Dir: t.TempDir(), State: &run.State{ID: "20261220-100000-abcdef"}}
	r.Project = r.Dir
	onlyOwnLines(t, "a warning of a run", said(func(c *command) {
		c.reportAdvance(r, engine.Outcome{Status: run.StatusStopped, Warn: []string{theirText}})
	}))
}

// An error that a whole command prints, through Main.
func TestMainPrintsNoControlCharacter(t *testing.T) {
	t.Parallel()
	code, out, errOut := ygg(t, "run", "--graph", "g", "--project", filepath.Join(t.TempDir(), theirText))
	if code != ExitRefused {
		t.Errorf("exit %d: %s", code, out)
	}
	onlyOwnLines(t, "run in no such project", errOut)
}

// A program that gives a credential may talk to the person: what it writes to standard error reaches the terminal as it is.
func TestACredentialsProgramHasTheTerminal(t *testing.T) {
	t.Parallel()
	f, err := os.Create(filepath.Join(t.TempDir(), "terminal"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c := newCommand(t.Context(), strings.NewReader(""), io.Discard, f)
	c.environ = func() []string { return []string{"PATH=" + os.Getenv("PATH")} }
	h := c.newHolder(&schema.Factory{Credentials: map[string]schema.CredentialSource{
		schema.CredentialOpenRouter: {Command: []string{"sh", "-c", `printf '\033[1mUnlock\033[0m' >&2; echo made-up`}},
	}})
	defer h.Close()
	if v, err := h.Get(t.Context(), schema.CredentialOpenRouter); err != nil || v != "made-up" {
		t.Fatalf("%q, %v", v, err)
	}
	if got := read(t, f.Name()); got != "\x1b[1mUnlock\x1b[0m" {
		t.Errorf("the terminal got %q", got)
	}
}

// Each text for standard error goes through shell.Tell, which keeps what comes from elsewhere below the line that it is on. A
// print of its own holds Odin's words alone, or a log.
func TestStandardErrorIsWrittenInOnePlace(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	own := map[string]bool{"groupHelp": true, "keptUpdate": true, "Log": true}
	seen := 0
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, path, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			fun, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			to := string(src[set.Position(call.Args[0].Pos()).Offset:set.Position(call.Args[0].End()).Offset])
			if to != "c.err" && to != "w" {
				return true
			}
			if fun.Sel.Name == "Tell" {
				seen++
				return true
			}
			if !strings.HasPrefix(fun.Sel.Name, "Fprint") {
				return true
			}
			for _, a := range call.Args[1:] {
				switch a := a.(type) {
				case *ast.BasicLit:
					continue
				case *ast.Ident:
					if a.Name == "usage" {
						continue
					}
				case *ast.CallExpr:
					name := ""
					switch f := a.Fun.(type) {
					case *ast.Ident:
						name = f.Name
					case *ast.SelectorExpr:
						name = f.Sel.Name
					}
					if own[name] || name == "Tame" {
						continue
					}
				}
				t.Errorf("%s writes to standard error itself: use shell.Tell", set.Position(call.Pos()))
				break
			}
			return true
		})
	}
	if seen < 50 {
		t.Errorf("%d texts seen: the test no longer sees them", seen)
	}
}
