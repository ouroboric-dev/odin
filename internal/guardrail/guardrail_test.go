package guardrail

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/git"
)

var ctx = context.Background()

const sha1 = "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"
const sha2 = "b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2"

// repo makes a git repo with one commit of files, and returns its folder and that commit.
func repo(t *testing.T, files map[string]string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	run(t, dir, "init", "-q", "-b", "main")
	return dir, commit(t, dir, "start", files)
}

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git.Run(ctx, dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.test"}, args...)...)
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return out
}

// commit writes the files (an empty body deletes the file) and commits them all.
func commit(t *testing.T, dir, msg string, files map[string]string) string {
	t.Helper()
	for p, body := range files {
		full := filepath.Join(dir, p)
		if body == "" {
			if err := os.Remove(full); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run(t, dir, "add", "-A")
	run(t, dir, "commit", "-q", "-m", msg)
	return run(t, dir, "rev-parse", "HEAD")
}

const list = `version: 1
guarded:
  - path: internal/engine/land.go
    why: what may land
  - path: "internal/gate/**"
    why: the gate store
  - path: "internal/**/*.go"
    why: all the code
`

func hits(t *testing.T, err error) []Hit {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("want a *guardrail.Error, got %v", err)
	}
	return e.Hits
}

func TestNoFileGuardsNothing(t *testing.T) {
	dir, start := repo(t, map[string]string{"a.txt": "a\n"})
	to := commit(t, dir, "change", map[string]string{"a.txt": "b\n", "guardrails.yaml.bak": "x\n"})
	if err := Check(ctx, Dir(dir), start, to, nil); err != nil {
		t.Fatalf("a repo with no guardrails.yaml guards nothing, got %v", err)
	}
}

func TestChangeToGuardedPathStopsWithItsWhy(t *testing.T) {
	dir, start := repo(t, map[string]string{"guardrails.yaml": list, "internal/engine/land.go": "a\n", "README.md": "r\n"})
	to := commit(t, dir, "change", map[string]string{"internal/engine/land.go": "b\n", "README.md": "s\n"})
	h := hits(t, Check(ctx, Dir(dir), start, to, nil))
	if len(h) != 1 || h[0].Path != "internal/engine/land.go" {
		t.Fatalf("want one hit on land.go (README.md is not guarded), got %+v", h)
	}
	if !strings.Contains(strings.Join(h[0].Why, "|"), "what may land") {
		t.Fatalf("the hit must carry the why, got %+v", h[0])
	}
}

func TestPathTwoEntriesMatchIsNamedOnceWithBothReasons(t *testing.T) {
	dir, start := repo(t, map[string]string{"guardrails.yaml": list, "internal/engine/land.go": "a\n"})
	to := commit(t, dir, "change", map[string]string{"internal/engine/land.go": "b\n"})
	h := hits(t, Check(ctx, Dir(dir), start, to, nil))
	if len(h) != 1 || len(h[0].Why) != 2 {
		t.Fatalf("want one hit with two reasons (land.go and internal/**/*.go), got %+v", h)
	}
}

func TestAnUnguardedChangePasses(t *testing.T) {
	dir, start := repo(t, map[string]string{"guardrails.yaml": list, "docs/a.md": "a\n"})
	to := commit(t, dir, "change", map[string]string{"docs/a.md": "b\n", "docs/new.md": "n\n"})
	if err := Check(ctx, Dir(dir), start, to, nil); err != nil {
		t.Fatalf("a change under no entry must pass, got %v", err)
	}
}

func TestDeleteStops(t *testing.T) {
	dir, start := repo(t, map[string]string{"guardrails.yaml": list, "internal/gate/store.txt": "s\n"})
	to := commit(t, dir, "delete", map[string]string{"internal/gate/store.txt": ""})
	h := hits(t, Check(ctx, Dir(dir), start, to, nil))
	if len(h) != 1 || h[0].Path != "internal/gate/store.txt" {
		t.Fatalf("a delete of a guarded path must stop, got %+v", h)
	}
}

func TestRenameOutOfAGuardedPathStops(t *testing.T) {
	dir, start := repo(t, map[string]string{"guardrails.yaml": list, "internal/gate/store.txt": "the store, with enough lines\nto be seen as a rename\nline three\nline four\n"})
	run(t, dir, "mv", "internal/gate/store.txt", "docs-store.txt")
	to := commit(t, dir, "rename", nil)
	h := hits(t, Check(ctx, Dir(dir), start, to, nil))
	if len(h) != 1 || h[0].Path != "internal/gate/store.txt" {
		t.Fatalf("a rename out of a guarded path must name the old path, got %+v", h)
	}
}

func TestRenameIntoAGuardedPathStops(t *testing.T) {
	dir, start := repo(t, map[string]string{"guardrails.yaml": list, "other.txt": "some text, with enough lines\nto be seen as a rename\nline three\nline four\n"})
	if err := os.MkdirAll(filepath.Join(dir, "internal/gate"), 0o755); err != nil {
		t.Fatal(err)
	}
	run(t, dir, "mv", "other.txt", "internal/gate/other.txt")
	to := commit(t, dir, "rename", nil)
	h := hits(t, Check(ctx, Dir(dir), start, to, nil))
	if len(h) != 1 || h[0].Path != "internal/gate/other.txt" {
		t.Fatalf("a rename into a guarded path must name the new path, got %+v", h)
	}
}

func TestTheListAtStartIsRead(t *testing.T) {
	dir, start := repo(t, map[string]string{"guardrails.yaml": list, "internal/engine/land.go": "a\n"})
	// The task takes the entry off the list and changes the path in one change.
	to := commit(t, dir, "sneak", map[string]string{
		"guardrails.yaml":         "version: 1\nguarded:\n  - path: unrelated.txt\n    why: x\n",
		"internal/engine/land.go": "b\n"})
	h := hits(t, Check(ctx, Dir(dir), start, to, nil))
	paths := []string{}
	for _, x := range h {
		paths = append(paths, x.Path)
	}
	if !strings.Contains(strings.Join(paths, ","), "internal/engine/land.go") {
		t.Fatalf("the list at start must guard land.go, got %v", paths)
	}
}

func TestTheListGuardsItselfWithoutBeingInIt(t *testing.T) {
	dir, start := repo(t, map[string]string{"guardrails.yaml": list})
	to := commit(t, dir, "edit", map[string]string{"guardrails.yaml": list + "  - path: more.txt\n    why: more\n"})
	h := hits(t, Check(ctx, Dir(dir), start, to, nil))
	if len(h) != 1 || h[0].Path != "guardrails.yaml" {
		t.Fatalf("an edit of guardrails.yaml must stop, got %+v", h)
	}
}

func TestEmptyingOrRemovingTheListStops(t *testing.T) {
	dir, start := repo(t, map[string]string{"guardrails.yaml": list})
	to := commit(t, dir, "remove", map[string]string{"guardrails.yaml": ""})
	h := hits(t, Check(ctx, Dir(dir), start, to, nil))
	if len(h) != 1 || h[0].Path != "guardrails.yaml" {
		t.Fatalf("removing guardrails.yaml must stop, got %+v", h)
	}
}

func TestAListAddedByTheTaskGuardsNothingYet(t *testing.T) {
	dir, start := repo(t, map[string]string{"a.txt": "a\n"})
	to := commit(t, dir, "add", map[string]string{"guardrails.yaml": list, "internal/engine/land.go": "x\n"})
	// No list at start: the repo guards nothing, and the task's own list is never the one that applies.
	if err := Check(ctx, Dir(dir), start, to, nil); err != nil {
		t.Fatalf("a list the task adds only tightens, and does not apply to the task, got %v", err)
	}
}

func TestAnInvalidListAtStartIsAnErrorNotAPass(t *testing.T) {
	dir, start := repo(t, map[string]string{"guardrails.yaml": "version: 7\nnonsense\n", "a.txt": "a\n"})
	to := commit(t, dir, "change", map[string]string{"a.txt": "b\n"})
	err := Check(ctx, Dir(dir), start, to, nil)
	var e *Error
	if err == nil || errors.As(err, &e) {
		t.Fatalf("a list that cannot be read must be an error that is not a stop, got %v", err)
	}
}

const umbrella = "owner: example\nvisibility: public\n"

func umb(extra string) string { return umbrella + extra }

const umbList = "version: 1\nguarded:\n  - path: umbrella.yaml\n    why: the shape of the tree\n"

func TestAnOdinPinCommitDoesNotStop(t *testing.T) {
	dir, start := repo(t, map[string]string{"guardrails.yaml": umbList, "umbrella.yaml": umbrella})
	to := commit(t, dir, "Pin the library voluspa", map[string]string{"umbrella.yaml": umb("libraries:\n  voluspa: " + sha1 + "\n")})
	if err := Check(ctx, Dir(dir), start, to, map[string]bool{to: true}); err != nil {
		t.Fatalf("a pin commit that Odin made must pass, got %v", err)
	}
}

func TestAPinCommitOdinDidNotMakeStops(t *testing.T) {
	dir, start := repo(t, map[string]string{"guardrails.yaml": umbList, "umbrella.yaml": umbrella})
	to := commit(t, dir, "Pin the library voluspa", map[string]string{"umbrella.yaml": umb("libraries:\n  voluspa: " + sha1 + "\n")})
	h := hits(t, Check(ctx, Dir(dir), start, to, map[string]bool{}))
	if len(h) != 1 || h[0].Path != "umbrella.yaml" {
		t.Fatalf("a commit that looks like a pin, made by a task, must stop, got %+v", h)
	}
}

func TestAPinCommitThatChangesAnotherKeyStops(t *testing.T) {
	dir, start := repo(t, map[string]string{"guardrails.yaml": umbList, "umbrella.yaml": umbrella})
	to := commit(t, dir, "Pin the library voluspa", map[string]string{"umbrella.yaml": "owner: someone-else\nvisibility: public\nlibraries:\n  voluspa: " + sha1 + "\n"})
	h := hits(t, Check(ctx, Dir(dir), start, to, map[string]bool{to: true}))
	if len(h) != 1 || h[0].Path != "umbrella.yaml" {
		t.Fatalf("a pin commit that also changes the owner must stop, got %+v", h)
	}
}

func TestAPinCommitThatTouchesAnotherFileStops(t *testing.T) {
	dir, start := repo(t, map[string]string{"guardrails.yaml": umbList, "umbrella.yaml": umbrella, "go.work": "go 1.26\n"})
	to := commit(t, dir, "Pin the library voluspa", map[string]string{
		"umbrella.yaml": umb("libraries:\n  voluspa: " + sha1 + "\n"), "go.work": "go 1.27\n"})
	h := hits(t, Check(ctx, Dir(dir), start, to, map[string]bool{to: true}))
	if len(h) == 0 || h[0].Path != "umbrella.yaml" {
		t.Fatalf("a commit that pins and changes another file is not a pin, so umbrella.yaml must stop, got %+v", h)
	}
}

func TestAPinThenATaskEditOfUmbrellaStops(t *testing.T) {
	dir, start := repo(t, map[string]string{"guardrails.yaml": umbList, "umbrella.yaml": umbrella})
	pin := commit(t, dir, "Pin the library voluspa", map[string]string{"umbrella.yaml": umb("libraries:\n  voluspa: " + sha1 + "\n")})
	to := commit(t, dir, "task", map[string]string{"umbrella.yaml": umb("libraries:\n  voluspa: " + sha2 + "\n")})
	h := hits(t, Check(ctx, Dir(dir), start, to, map[string]bool{pin: true}))
	if len(h) != 1 || h[0].Path != "umbrella.yaml" {
		t.Fatalf("every commit that touches umbrella.yaml must be Odin's pin, got %+v", h)
	}
}

func TestTwoOdinPinsPass(t *testing.T) {
	dir, start := repo(t, map[string]string{"guardrails.yaml": umbList, "umbrella.yaml": umbrella})
	p1 := commit(t, dir, "Pin the library voluspa", map[string]string{"umbrella.yaml": umb("libraries:\n  voluspa: " + sha1 + "\n")})
	p2 := commit(t, dir, "Pin the library voluspa", map[string]string{"umbrella.yaml": umb("libraries:\n  voluspa: " + sha2 + "\n")})
	if err := Check(ctx, Dir(dir), start, p2, map[string]bool{p1: true, p2: true}); err != nil {
		t.Fatalf("Odin's own pins must pass, got %v", err)
	}
}

func TestCheckPathsReadsTheListAtTheCommit(t *testing.T) {
	dir, at := repo(t, map[string]string{"guardrails.yaml": "version: 1\nguarded:\n  - path: products/yggdrasil\n    why: the release\n", "a.txt": "a\n"})
	h := hits(t, CheckPaths(ctx, Dir(dir), at, []string{"a.txt", "products/yggdrasil"}))
	if len(h) != 1 || h[0].Path != "products/yggdrasil" || h[0].Why[0] != "the release" {
		t.Fatalf("want the one guarded path with its why, got %+v", h)
	}
	if err := CheckPaths(ctx, Dir(dir), at, []string{"a.txt"}); err != nil {
		t.Fatalf("an unguarded path must pass, got %v", err)
	}
	if err := CheckPaths(ctx, Dir(dir), at, nil); err != nil {
		t.Fatalf("no path must pass, got %v", err)
	}
}

func TestCheckPathsGuardsTheListAndGuardsNothingWithNoList(t *testing.T) {
	dir, at := repo(t, map[string]string{"guardrails.yaml": list})
	if h := hits(t, CheckPaths(ctx, Dir(dir), at, []string{"guardrails.yaml"})); len(h) != 1 {
		t.Fatalf("the list guards itself, got %+v", h)
	}
	bare, at2 := repo(t, map[string]string{"a.txt": "a\n"})
	if err := CheckPaths(ctx, Dir(bare), at2, []string{"guardrails.yaml", "a.txt"}); err != nil {
		t.Fatalf("a repo with no list guards nothing, got %v", err)
	}
}

func TestNoChangeTouchesNoGuardedPath(t *testing.T) {
	dir, at := repo(t, map[string]string{"guardrails.yaml": "version: 1\nguarded:\n  - path: \"**\"\n    why: all of it\n"})
	if err := Check(ctx, Dir(dir), at, at, nil); err != nil {
		t.Errorf("Check() of a commit against itself = %v; want a pass", err)
	}
	run(t, dir, "commit", "-q", "--allow-empty", "-m", "the same tree")
	if err := Check(ctx, Dir(dir), at, "HEAD", nil); err != nil {
		t.Errorf("Check() of two commits of one tree = %v; want a pass", err)
	}
}

func TestAGuardedSubmoduleIsCheckedWhateverGitmodulesSays(t *testing.T) {
	dir, _ := repo(t, map[string]string{"guardrails.yaml": "version: 1\nguarded:\n  - path: lib\n    why: the library\n",
		".gitmodules": "[submodule \"lib\"]\n\tpath = lib\n\turl = https://example.test/lib\n\tignore = all\n"})
	link := func(sha string) string {
		run(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+sha+",lib")
		run(t, dir, "commit", "-q", "-m", "lib")
		return run(t, dir, "rev-parse", "HEAD")
	}
	start := link(sha1)
	var ge *Error
	if err := Check(ctx, Dir(dir), start, link(sha2), nil); !errors.As(err, &ge) || len(ge.Hits) != 1 || ge.Hits[0].Path != "lib" {
		t.Errorf("Check() = %v; want a stop that names lib", err)
	}
}

// A path is an agent's words and a reason a file's: neither reaches a terminal or a gate file as more than its text.
func TestAStopHoldsNoControlCharacter(t *testing.T) {
	text := (&Error{Hits: []Hit{{Path: "a\n## Approved\x1b[2J.md", Why: []string{"one\x1b]0;x\x07\ntwo\n"}}, {Path: "b\x9b2J", Why: []string{"\u202eok"}}}}).Error()
	if got := strings.Count(text, "\n"); got != 2 {
		t.Errorf("the stop has %d line breaks, want one for each path:\n%q", got, text)
	}
	for _, bad := range []string{"\x1b", "\x07", "\x9b", "\u202e"} {
		if strings.Contains(text, bad) {
			t.Errorf("the stop holds %q: %q", bad, text)
		}
	}
	if !strings.Contains(text, "two") {
		t.Errorf("the reason lost its words: %q", text)
	}
}

func TestTheCheckJudgesTheCommitsThemselves(t *testing.T) {
	dir, start := repo(t, map[string]string{"guardrails.yaml": "version: 1\nguarded:\n  - path: a.md\n    why: the page\n", "a.md": "one\n"})
	to := commit(t, dir, "two", map[string]string{"a.md": "two\n"})
	run(t, dir, "replace", to, start)
	var ge *Error
	if err := Check(ctx, Dir(dir), start, to, nil); !errors.As(err, &ge) || len(ge.Hits) != 1 {
		t.Errorf("Check() = %v; want a stop that names a.md", err)
	}
}
