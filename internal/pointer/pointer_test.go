package pointer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/leaf"
	"github.com/ouroboric-dev/odin/internal/shrink"
	"github.com/ouroboric-dev/odin/internal/tree"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

var ctx = context.Background()

func ok(context.Context) error { return nil }

// landed returns the instance root, the gallery umbrella, and a spec moving its repos/api pointer
// to a new commit on the leaf's main.
func landed(t *testing.T) (string, tree.Node, Spec) {
	t.Helper()
	root := treetest.Build(t, treetest.Standard())
	nodes, err := tree.Resolve(ctx, root, "projects/gallery/repos/api")
	if err != nil {
		t.Fatal(err)
	}
	l, err := leaf.Open(nodes[2])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.StartBranch(ctx, "ygg/run1", "main"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.Dir(), "feature.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	head, _, err := l.Checkpoint(ctx, "feature")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Git(ctx, "update-ref", "refs/heads/main", head); err != nil { // as the merge gate lands it
		t.Fatal(err)
	}
	return root, nodes[1], Spec{Parent: nodes[1], Child: "repos/api", Leaf: l, To: head,
		Lock: filepath.Join(nodes[1].Dir, ".factory", "locks", "project.lock"), Check: ok, Acceptance: ok,
		Message: "Move repos/api (run run1)"}
}

func gitlink(t *testing.T, dir, path string) string {
	t.Helper()
	sha, err := git.Run(ctx, dir, "rev-parse", "HEAD:"+path)
	if err != nil {
		t.Fatal(err)
	}
	return sha
}

func count(t *testing.T, dir string) string {
	t.Helper()
	n, err := git.Run(ctx, dir, "rev-list", "--count", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestMoveCommitsOneLevelOnly(t *testing.T) {
	root, parent, spec := landed(t)
	rootCommits := count(t, root)
	res, err := Move(ctx, spec)
	if err != nil {
		t.Fatalf("Move() = %v", err)
	}
	if got := gitlink(t, parent.Dir, "repos/api"); got != spec.To || res.To != spec.To || res.Commit == "" {
		t.Errorf("the gallery points at %s (result %+v), want %s", got, res, spec.To)
	}
	if msg, _ := git.Run(ctx, parent.Dir, "log", "-1", "--format=%s"); msg != spec.Message {
		t.Errorf("commit message = %q", msg)
	}
	if count(t, root) != rootCommits {
		t.Error("the move committed in the root too; a move spans one level (spec §3.4)")
	}
	if again, err := Move(ctx, spec); err != nil || again.Commit != "" {
		t.Errorf("a second Move() to the same commit = %+v, %v; want no commit", again, err)
	}
}

func TestMoveRunsTheChecksAndTheAcceptanceTests(t *testing.T) {
	_, parent, spec := landed(t)
	before := gitlink(t, parent.Dir, "repos/api")
	for name, change := range map[string]func(*Spec){
		"leaf checks fail": func(s *Spec) { s.Check = func(context.Context) error { return errors.New("unit tests fail") } },
		"acceptance fails": func(s *Spec) { s.Acceptance = func(context.Context) error { return errors.New("e2e fails") } },
	} {
		s := spec
		change(&s)
		_, err := Move(ctx, s)
		var r *Refused
		if !errors.As(err, &r) {
			t.Errorf("%s: Move() = %v, want *Refused", name, err)
		}
		if got := gitlink(t, parent.Dir, "repos/api"); got != before {
			t.Errorf("%s: the pointer moved", name)
		}
	}
}

func TestMoveCommitsGeneratedFilesUnderTheShrinkGuard(t *testing.T) {
	_, parent, spec := landed(t)
	repos := filepath.Join(parent.Dir, "REPOS.md")
	write := func(rows int) {
		t.Helper()
		if err := os.WriteFile(repos, []byte(strings.Repeat("| repo | api |\n", rows)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(10)
	if _, err := git.Run(ctx, parent.Dir, "add", "REPOS.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := git.Run(ctx, parent.Dir, "commit", "-q", "-m", "REPOS.md"); err != nil {
		t.Fatal(err)
	}
	spec.Generated = []string{"REPOS.md"}
	write(3)
	_, err := Move(ctx, spec)
	var se *shrink.Error
	if !errors.As(err, &se) {
		t.Fatalf("Move() = %v, want the shrink guard's refusal", err)
	}
	if got := gitlink(t, parent.Dir, "repos/api"); got == spec.To {
		t.Error("the pointer moved past the shrink guard")
	}
	spec.SkipShrink = true // the operator approved shrink-guard for this move
	if _, err := Move(ctx, spec); err != nil {
		t.Fatalf("Move() with the guard approved = %v", err)
	}
	if files, _ := git.Run(ctx, parent.Dir, "show", "--name-only", "--format=", "HEAD"); files != "REPOS.md\nrepos/api" {
		t.Errorf("the move commits %q, want the generated file and the pointer", files)
	}
}

func TestMoveRefusesOtherStagedChanges(t *testing.T) {
	_, parent, spec := landed(t)
	if err := os.WriteFile(filepath.Join(parent.Dir, "notes.md"), []byte("a person's note\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := git.Run(ctx, parent.Dir, "add", "notes.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := Move(ctx, spec); err == nil || !strings.Contains(err.Error(), "notes.md") {
		t.Errorf("Move() = %v, want a refusal naming the staged notes.md", err)
	}
	if staged, _ := git.Run(ctx, parent.Dir, "diff", "--cached", "--name-only"); staged != "notes.md" {
		t.Errorf("the person's staged change was touched: %q", staged)
	}
}

// Leaf code can rewrite the leaf's .git file. The parent's git must never read it (decision 3): a
// rewritten .git is refused as a policy violation, and the pointer stays.
func TestMoveRefusesARewrittenGitFile(t *testing.T) {
	_, parent, spec := landed(t)
	before := gitlink(t, parent.Dir, "repos/api")
	spec.Check = func(context.Context) error {
		return os.WriteFile(filepath.Join(spec.Leaf.Dir(), ".git"), []byte("gitdir: /nonexistent\n"), 0o644)
	}
	_, err := Move(ctx, spec)
	if !leaf.IsPolicy(err) {
		t.Fatalf("Move() = %v, want a leaf policy violation", err)
	}
	if got := gitlink(t, parent.Dir, "repos/api"); got != before {
		t.Error("the pointer moved although the leaf's .git was rewritten")
	}
}

func TestMoveStopsAtTheGuardBeforeTheChecksAndTheCommit(t *testing.T) {
	_, parent, spec := landed(t)
	before, _ := git.Run(ctx, parent.Dir, "rev-parse", "HEAD")
	stop := errors.New("guarded path repos/api")
	var got []string
	spec.Guard = func(_ context.Context, changed []string, _ string) error { got = changed; return stop }
	spec.Generated = []string{"INDEX.md"}
	spec.Check = func(context.Context) error { t.Error("the leaf's checks ran although the guard refused"); return nil }
	spec.Acceptance = func(context.Context) error {
		t.Error("the acceptance tests ran although the guard refused")
		return nil
	}
	if _, err := Move(ctx, spec); !errors.Is(err, stop) {
		t.Fatalf("Move() = %v, want the guard's own error", err)
	}
	var r *Refused
	if _, err := Move(ctx, spec); errors.As(err, &r) {
		t.Errorf("Move() = %v; a guard is not a Refused", err)
	}
	if after, _ := git.Run(ctx, parent.Dir, "rev-parse", "HEAD"); after != before {
		t.Errorf("the parent moved from %s to %s although the guard refused", before, after)
	}
	if strings.Join(got, ",") != "repos/api,INDEX.md" {
		t.Errorf("the guard was asked about %v, want the child's path and the generated files", got)
	}
}

func TestMoveCommitsWhenTheGuardPasses(t *testing.T) {
	_, parent, spec := landed(t)
	spec.Guard = func(context.Context, []string, string) error { return nil }
	if _, err := Move(ctx, spec); err != nil {
		t.Fatalf("Move() = %v", err)
	}
	if gitlink(t, parent.Dir, "repos/api") != spec.To {
		t.Error("the pointer did not move")
	}
}

// The commit holds the pointer and the generated files alone, so what is staged is looked at after the checks too.
func TestMoveRefusesAChangeThatIsStagedWhileTheChecksRun(t *testing.T) {
	_, parent, spec := landed(t)
	before := gitlink(t, parent.Dir, "repos/api")
	spec.Acceptance = func(context.Context) error {
		if err := os.WriteFile(filepath.Join(parent.Dir, "notes.md"), []byte("a person's note\n"), 0o644); err != nil {
			return err
		}
		_, err := git.Run(ctx, parent.Dir, "add", "notes.md")
		return err
	}
	if _, err := Move(ctx, spec); err == nil || !strings.Contains(err.Error(), "notes.md") {
		t.Errorf("Move() = %v, want a refusal naming the staged notes.md", err)
	}
	if got := gitlink(t, parent.Dir, "repos/api"); got != before {
		t.Error("the pointer moved")
	}
	if staged, _ := git.Run(ctx, parent.Dir, "diff", "--cached", "--name-only"); staged != "notes.md" {
		t.Errorf("the person's staged change was touched: %q", staged)
	}
}

func TestMoveLooksAtStagedSubmodulesToo(t *testing.T) {
	_, parent, spec := landed(t)
	if err := os.WriteFile(filepath.Join(parent.Dir, ".gitmodules"), []byte("[submodule \"lib\"]\n\tpath = lib\n\turl = https://example.test/lib\n\tignore = all\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := func(c string) []string {
		return []string{"update-index", "--add", "--cacheinfo", "160000," + strings.Repeat(c, 40) + ",lib"}
	}
	for _, args := range [][]string{{"add", ".gitmodules"}, link("a"), {"commit", "-q", "-m", "lib"}, link("b")} {
		if _, err := git.Run(ctx, parent.Dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Move(ctx, spec); err == nil || !strings.Contains(err.Error(), "staged changes") || !strings.Contains(err.Error(), "lib") {
		t.Errorf("Move() = %v, want a refusal naming the staged lib", err)
	}
}

// A person commits to main after the landing: main is ahead of the leaf and holds the landed commit.
// The move takes main as it is, runs the checks on its tip, and moves the pointer to it.
func TestMoveTakesMainAheadOfTheLeaf(t *testing.T) {
	_, parent, spec := landed(t)
	if _, err := spec.Leaf.Git(ctx, "switch", "-q", "main"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(spec.Leaf.Dir(), "person.txt"), []byte("a person's\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "person.txt"}, {"commit", "-q", "-m", "a person's person.txt"}} {
		if _, err := spec.Leaf.Git(ctx, args...); err != nil {
			t.Fatal(err)
		}
	}
	tip, err := spec.Leaf.Rev(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := spec.Leaf.Git(ctx, "switch", "-q", "ygg/run1"); err != nil { // the leaf stands at the landed commit again
		t.Fatal(err)
	}
	spec.To = tip
	atCheck := ""
	spec.Check = func(ctx context.Context) error {
		head, err := spec.Leaf.Head(ctx)
		if err != nil {
			return err
		}
		atCheck = head
		return nil
	}
	res, err := Move(ctx, spec)
	if err != nil {
		t.Fatalf("Move() = %v", err)
	}
	if atCheck != tip {
		t.Errorf("the checks ran at %s, want main's tip %s", atCheck, tip)
	}
	if got := gitlink(t, parent.Dir, "repos/api"); got != tip || res.To != tip || res.Commit == "" {
		t.Errorf("the gallery points at %s (result %+v), want %s", got, res, tip)
	}
	if head, _ := spec.Leaf.Head(ctx); head != tip {
		t.Errorf("the leaf stands at %s, want main's tip %s", head, tip)
	}
}

// Main no longer holds the leaf's commit: the move refuses and stands the leaf where it was.
func TestMoveRefusesAHeadThatMainDoesNotHold(t *testing.T) {
	_, parent, spec := landed(t)
	landedCommit := spec.To
	if _, err := spec.Leaf.Git(ctx, "update-ref", "refs/heads/main", landedCommit+"^"); err != nil { // main back to before the landing
		t.Fatal(err)
	}
	spec.To = landedCommit + "^"
	before := gitlink(t, parent.Dir, "repos/api")
	if _, err := Move(ctx, spec); err == nil {
		t.Error("Move() succeeded, want a refusal: main does not hold the leaf's commit")
	}
	if got := gitlink(t, parent.Dir, "repos/api"); got != before {
		t.Error("the pointer moved although main does not hold the leaf's commit")
	}
	if head, _ := spec.Leaf.Head(ctx); head != landedCommit {
		t.Errorf("the leaf stands at %s, want the landed commit %s", head, landedCommit)
	}
}
