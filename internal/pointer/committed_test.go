package pointer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/shrink"
)

// The names of the generated files are literal paths, and the guard is asked about the paths that the move commits.

func inParent(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for p, text := range files {
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git.Run(ctx, dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func committed(t *testing.T, dir string) string {
	t.Helper()
	return strings.ReplaceAll(gitOut(t, dir, "-c", "core.quotePath=false", "show", "--name-only", "--format=", "HEAD"), "\n", ",")
}

func TestAGeneratedNameIsALiteralPath(t *testing.T) {
	_, parent, spec := landed(t)
	inParent(t, parent.Dir, map[string]string{"ops/*.txt": "itself\n", "ops/a.txt": "a\n", "ops/b.md": "b\n"})
	spec.Generated = []string{"ops/*.txt", "./ops//b.md"}
	var asked []string
	spec.Guard = func(_ context.Context, changed []string, _ string) error { asked = changed; return nil }
	if _, err := Move(ctx, spec); err != nil {
		t.Fatalf("Move() = %v", err)
	}
	if got := committed(t, parent.Dir); got != "ops/*.txt,ops/b.md,repos/api" {
		t.Errorf("the move commits %q", got)
	}
	if got := strings.Join(asked, ","); got != "repos/api,ops/*.txt,ops/b.md" {
		t.Errorf("the guard was asked about %q", got)
	}
	if st := gitOut(t, parent.Dir, "status", "--porcelain", "--untracked-files=no"); st != "" {
		t.Errorf("the index or the files differ from the commit: %q", st)
	}
}

func TestAGeneratedFileThatNobodyMadeFailsTheMove(t *testing.T) {
	_, parent, spec := landed(t)
	inParent(t, parent.Dir, map[string]string{"ops/a.txt": "a\n"})
	spec.Generated = []string{"ops/*.txt"}
	if _, err := Move(ctx, spec); err == nil || !strings.Contains(err.Error(), "ops/*.txt") {
		t.Errorf("Move() = %v, want an error that names the file", err)
	}
	if st := gitOut(t, parent.Dir, "diff", "--cached", "--name-only"); st != "" {
		t.Errorf("the move that failed left %q staged", st)
	}
}

func TestAGeneratedNameIsNoFolder(t *testing.T) {
	_, parent, spec := landed(t)
	inParent(t, parent.Dir, map[string]string{"ops/a.txt": "a\n"})
	spec.SkipShrink = true
	for _, name := range []string{"ops", "ops/", ".", "repos/api"} {
		spec.Generated = []string{name}
		if _, err := Move(ctx, spec); err == nil || !strings.Contains(err.Error(), "folder") {
			t.Errorf("%s: Move() = %v, want an error that says it is a folder", name, err)
		}
	}
}

// Where a generated file takes the place of a folder, the commit takes the files of the folder away.
func TestTheGuardIsAskedAboutEachPathOfTheCommit(t *testing.T) {
	_, parent, spec := landed(t)
	inParent(t, parent.Dir, map[string]string{"ops/a.txt": "a\n"})
	gitOut(t, parent.Dir, "add", "ops")
	gitOut(t, parent.Dir, "commit", "-q", "-m", "ops")
	head := gitOut(t, parent.Dir, "rev-parse", "HEAD")
	spec.Generated, spec.SkipShrink = []string{"ops"}, true
	stop := errors.New("guarded")
	calls := 0
	spec.Guard = func(_ context.Context, changed []string, _ string) error {
		calls++
		if slices.Contains(changed, "ops/a.txt") {
			return stop
		}
		return nil
	}
	if err := os.RemoveAll(filepath.Join(parent.Dir, "ops")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent.Dir, "ops"), []byte("one file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Move(ctx, spec); !errors.Is(err, stop) || calls != 1 {
		t.Errorf("Move() = %v after %d calls of the guard, want a stop at the first", err, calls)
	}
	if now := gitOut(t, parent.Dir, "rev-parse", "HEAD"); now != head {
		t.Error("the parent moved")
	}
	if st := gitOut(t, parent.Dir, "diff", "--cached", "--name-only"); st != "" {
		t.Errorf("a stop left %q staged", st)
	}
}

// The generated files are read after the checks, so the guard is asked before them and after.
func TestTheGuardIsAskedAgainAboutTheCommit(t *testing.T) {
	_, parent, spec := landed(t)
	inParent(t, parent.Dir, map[string]string{"INDEX.md": "x\n"})
	spec.Generated = []string{"INDEX.md"}
	var asked []string
	spec.Guard = func(_ context.Context, changed []string, _ string) error {
		asked = append(asked, strings.Join(changed, ","))
		return nil
	}
	if _, err := Move(ctx, spec); err != nil {
		t.Fatal(err)
	}
	if want := []string{"repos/api,INDEX.md", "repos/api,INDEX.md"}; !slices.Equal(asked, want) {
		t.Errorf("the guard was asked about %q, want %q", asked, want)
	}
}

// The tree that the guard passed last is the one that is committed, whatever becomes of the files meanwhile.
func TestTheTreeThatTheGuardPassedIsCommitted(t *testing.T) {
	_, parent, spec := landed(t)
	inParent(t, parent.Dir, map[string]string{"INDEX.md": "first\n"})
	spec.Generated, spec.SkipShrink = []string{"INDEX.md"}, true
	var passed string
	calls := 0
	spec.Guard = func(_ context.Context, _ []string, tree string) error {
		calls++
		passed = tree
		if calls == 2 {
			inParent(t, parent.Dir, map[string]string{"INDEX.md": "later\n"})
		}
		return nil
	}
	if _, err := Move(ctx, spec); err != nil {
		t.Fatal(err)
	}
	if got := gitOut(t, parent.Dir, "rev-parse", "HEAD^{tree}"); got != passed {
		t.Errorf("the commit has the tree %s, and the guard passed %s", got, passed)
	}
	if got := gitOut(t, parent.Dir, "show", "HEAD:INDEX.md"); got != "first" {
		t.Errorf("the commit holds %q, want what the guard passed", got)
	}
}

// A move that was stopped between its two last steps leaves its own changes staged. The next one says so.
func TestAMoveSaysThatStagedChangesMayBeItsOwn(t *testing.T) {
	_, parent, spec := landed(t)
	gitOut(t, parent.Dir, "update-index", "--cacheinfo", "160000,"+spec.To+","+spec.Child)
	_, err := Move(ctx, spec)
	if err == nil || !strings.Contains(err.Error(), spec.Child) || !strings.Contains(err.Error(), "A move that was stopped may have left them") {
		t.Fatalf("Move() = %v", err)
	}
	gitOut(t, parent.Dir, "reset", "-q")
	if _, err := Move(ctx, spec); err != nil {
		t.Errorf("Move() after git reset = %v", err)
	}
}

// The shrink guard counts the rows of what is committed, whatever becomes of the file meanwhile.
func TestTheShrinkGuardReadsTheTreeThatIsCommitted(t *testing.T) {
	const long, short = "1\n2\n3\n4\n5\n6\n", "1\n"
	for name, c := range map[string]struct {
		judged, later string
		refused       bool
	}{
		"rows lost in the tree, and back in the folder": {short, long, true},
		"rows in the tree, and lost in the folder":      {long + "7\n", short, false},
	} {
		t.Run(name, func(t *testing.T) {
			_, parent, spec := landed(t)
			inParent(t, parent.Dir, map[string]string{"INDEX.md": long})
			gitOut(t, parent.Dir, "add", "INDEX.md")
			gitOut(t, parent.Dir, "-c", "user.name=p", "-c", "user.email=p@example.test", "commit", "-q", "-m", "index")
			inParent(t, parent.Dir, map[string]string{"INDEX.md": c.judged})
			spec.Generated = []string{"INDEX.md"}
			calls := 0
			spec.Guard = func(context.Context, []string, string) error {
				if calls++; calls == 2 {
					inParent(t, parent.Dir, map[string]string{"INDEX.md": c.later})
				}
				return nil
			}
			_, err := Move(ctx, spec)
			var lost *shrink.Error
			if errors.As(err, &lost) != c.refused || !c.refused && err != nil {
				t.Errorf("Move() = %v; want it refused by the shrink guard: %v", err, c.refused)
			}
		})
	}
}
