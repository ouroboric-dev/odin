package git

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/programtest"
)

// starters is each function in the Go source under dirs, but for the tests, that starts a program git by its name, as <package>.<name>.
func starters(t *testing.T, dirs ...string) []string {
	t.Helper()
	var found []string
	for _, dir := range dirs {
		if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				return err
			}
			for _, decl := range file.Decls {
				name := file.Name.Name + ".var"
				if f, ok := decl.(*ast.FuncDecl); ok {
					name = file.Name.Name + "." + f.Name.Name
				}
				ast.Inspect(decl, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					if sel, ok := call.Fun.(*ast.SelectorExpr); !ok || !slices.Contains([]string{"Command", "CommandContext", "LookPath"}, sel.Sel.Name) {
						return true
					}
					for _, arg := range call.Args {
						if lit, ok := arg.(*ast.BasicLit); ok && lit.Value == `"git"` && !slices.Contains(found, name) {
							found = append(found, name)
						}
					}
					return true
				})
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	slices.Sort(found)
	return found
}

// command starts git with env(); gitCommand makes the fixtures of a tool, with an environment of its own.
func TestOnlyPushUsesTheOperatorsSettings(t *testing.T) {
	want := []string{"fixture.gitCommand", "git.PushAsOperator", "git.command"}
	if got := starters(t, "..", filepath.Join("..", "..", "cmd")); !slices.Equal(got, want) {
		t.Errorf("git is started by %q, want %q alone: every other caller goes through command, which leaves the operator's settings out", got, want)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte("package x\n\nfunc f() { exec.Command(\"git\", \"push\") }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := starters(t, dir); !slices.Equal(got, []string{"x.f"}) {
		t.Errorf("the look finds %q, want x.f", got)
	}
}

// What the operator's config says of a push adds nothing to the one branch: no tag, no submodule and no force.
func TestPushAsOperatorPushesOneBranch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "config"))
	mark := filepath.Join(home, "mark")
	config := "[push]\n\tfollowTags = true\n\trecurseSubmodules = on-demand\n\tdefault = matching\n[remote \"origin\"]\n\tpush = +refs/heads/*:refs/heads/*\n"
	if err := os.WriteFile(filepath.Join(home, "config"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	do := func(dir string, args ...string) string {
		t.Helper()
		out, err := Run(t.Context(), dir, append([]string{"-c", "maintenance.auto=false"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	bare, dir := filepath.Join(home, "bare.git"), filepath.Join(home, "work")
	do(home, "init", "-q", "--bare", bare)
	do(home, "init", "-q", dir)
	do(dir, "remote", "add", "origin", "../bare.git")
	do(dir, "commit", "-q", "--allow-empty", "-m", "one")
	one := do(dir, "rev-parse", "HEAD")
	do(dir, "tag", "-a", "-m", "v1", "v1")
	do(dir, "branch", "other")
	// Hooks of the repository to push from, by a file and by its config. (Those of a remote on this machine are that repository's own.)
	hook := "echo ran >>'" + mark + "'"
	if err := os.MkdirAll(filepath.Join(dir, ".git", "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	programtest.Write(t, filepath.Join(dir, ".git", "hooks", "pre-push"), "#!/bin/sh\n"+hook+"\n")
	do(dir, "config", "hook.x.command", hook)
	do(dir, "config", "hook.x.event", "pre-push")
	do(dir, "config", "--add", "hook.x.event", "reference-transaction")
	p := OperatorPush{GitDir: filepath.Join(dir, ".git"), Dir: dir, Remote: "origin", Commit: one, Branch: "ygg/x"}
	var said strings.Builder
	if err := PushAsOperator(t.Context(), p, &said); err != nil {
		t.Fatalf("%v: %s", err, said.String())
	}
	if got := do(bare, "for-each-ref", "--format=%(refname) %(objectname)"); got != "refs/heads/ygg/x "+one {
		t.Errorf("the remote has %q, want the one branch", got)
	}
	// A commit that is not built on the one there goes nowhere.
	do(dir, "switch", "-q", "--orphan", "else")
	do(dir, "commit", "-q", "--allow-empty", "-m", "two")
	p.Commit = do(dir, "rev-parse", "HEAD")
	said.Reset()
	if err := PushAsOperator(t.Context(), p, &said); err == nil || !strings.Contains(said.String(), "[rejected]") {
		t.Errorf("a push that needs force: %v: %s", err, said.String())
	}
	if got := do(bare, "rev-parse", "refs/heads/ygg/x"); got != one {
		t.Errorf("the branch at the remote moved to %s", got)
	}
	if b, err := os.ReadFile(mark); err == nil {
		t.Errorf("a hook ran: %s", b)
	}
	plain := exec.Command("git", "push", "origin", "HEAD:refs/heads/plain")
	plain.Dir = dir
	_ = plain.Run()
	if _, err := os.Stat(mark); err != nil {
		t.Errorf("a plain push runs no hook, so the plant does not work: %v", err)
	}
}
