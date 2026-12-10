package library

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// g runs git in dir with its own identity and no global config, and returns its trimmed output.
func g(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@localhost", "-c", "commit.gpgsign=false", "-c", "protocol.file.allow=always"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func put(t *testing.T, dir, name, body string, mode os.FileMode) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
}

func newRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	g(t, dir, "init", "-q")
	return dir
}

func commit(t *testing.T, dir, msg string) string {
	t.Helper()
	g(t, dir, "add", "-A")
	g(t, dir, "commit", "-q", "-m", msg)
	return g(t, dir, "rev-parse", "HEAD")
}

func TestALibraryIsReadAtItsCommitNotItsWorkingTree(t *testing.T) {
	dir := newRepo(t)
	put(t, dir, "library.yaml", "name: x\n", 0o644)
	put(t, dir, "steps/a/prompt.md", "old prompt\n", 0o644)
	put(t, dir, "bin/run.sh", "#!/bin/sh\n", 0o755)
	first := commit(t, dir, "one")
	put(t, dir, "steps/a/prompt.md", "new prompt\n", 0o644)
	second := commit(t, dir, "two")
	// The working tree moves on: an edit, a deletion and an untracked file.
	put(t, dir, "steps/a/prompt.md", "dirty prompt\n", 0o644)
	if err := os.Remove(filepath.Join(dir, "library.yaml")); err != nil {
		t.Fatal(err)
	}
	put(t, dir, "untracked.md", "u\n", 0o644)

	head, err := Head(dir)
	if err != nil || head != second {
		t.Fatalf("Head = %q, %v; want %q", head, err, second)
	}
	f, err := Open(dir, first)
	if err != nil {
		t.Fatal(err)
	}
	if err := fstest.TestFS(f, "library.yaml", "steps/a/prompt.md", "bin/run.sh"); err != nil {
		t.Fatal(err)
	}
	if b, err := fs.ReadFile(f, "steps/a/prompt.md"); err != nil || string(b) != "old prompt\n" {
		t.Fatalf("read at first = %q, %v", b, err)
	}
	if b, err := fs.ReadFile(f, "library.yaml"); err != nil || string(b) != "name: x\n" {
		t.Fatalf("a file deleted from the working tree must still read: %q, %v", b, err)
	}
	if _, err := fs.Stat(f, "untracked.md"); err == nil {
		t.Fatal("an untracked file is not in the library")
	}
	f2, err := Open(dir, second)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := fs.ReadFile(f2, "steps/a/prompt.md"); string(b) != "new prompt\n" {
		t.Fatalf("read at second = %q", b)
	}
	for name, want := range map[string]fs.FileMode{"library.yaml": 0o644, "bin/run.sh": 0o755} {
		st, err := fs.Stat(f, name)
		if err != nil || st.Mode() != want {
			t.Fatalf("Stat(%s) = %v, %v; want mode %v", name, st, err, want)
		}
	}
	if st, err := fs.Stat(f, "steps"); err != nil || !st.IsDir() {
		t.Fatalf("steps must be a directory: %v, %v", st, err)
	}
	var seen []string
	if err := fs.WalkDir(f, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			seen = append(seen, p)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(seen, ",") != "bin/run.sh,library.yaml,steps/a/prompt.md" {
		t.Fatalf("walk saw %v", seen)
	}
	// The working tree is as the test left it: nothing was checked out.
	if b, _ := os.ReadFile(filepath.Join(dir, "steps/a/prompt.md")); string(b) != "dirty prompt\n" {
		t.Fatalf("the working tree changed: %q", b)
	}
	if ok, err := Has(dir, first); err != nil || !ok {
		t.Fatalf("Has(first) = %v, %v", ok, err)
	}
	if ok, err := Has(dir, strings.Repeat("a", 40)); err != nil || ok {
		t.Fatalf("Has(missing) = %v, %v; want false, nil", ok, err)
	}
}

func TestALibraryRefusesLinksAndSubmodules(t *testing.T) {
	t.Run("symlink", func(t *testing.T) {
		dir := newRepo(t)
		put(t, dir, "library.yaml", "x\n", 0o644)
		if err := os.Symlink("/etc/passwd", filepath.Join(dir, "evil-link")); err != nil {
			t.Fatal(err)
		}
		c := commit(t, dir, "link")
		_, err := Open(dir, c)
		if err == nil || !strings.Contains(err.Error(), "evil-link") {
			t.Fatalf("err = %v; want a refusal naming evil-link", err)
		}
	})
	t.Run("submodule", func(t *testing.T) {
		dir := newRepo(t)
		put(t, dir, "library.yaml", "x\n", 0o644)
		commit(t, dir, "base")
		sha := g(t, dir, "rev-parse", "HEAD")
		g(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+sha+",vendor/sub")
		g(t, dir, "commit", "-q", "-m", "sub")
		c := g(t, dir, "rev-parse", "HEAD")
		_, err := Open(dir, c)
		if err == nil || !strings.Contains(err.Error(), "vendor/sub") {
			t.Fatalf("err = %v; want a refusal naming vendor/sub", err)
		}
	})
}

func TestReadingALibraryRunsNoHook(t *testing.T) {
	dir := newRepo(t)
	put(t, dir, "library.yaml", "x\n", 0o644)
	c := commit(t, dir, "one")
	marker := filepath.Join(t.TempDir(), "ran")
	hooks := filepath.Join(dir, ".git", "hooks")
	for _, h := range []string{"post-checkout", "post-commit", "post-merge", "post-index-change", "reference-transaction", "pre-commit", "fsmonitor-watchman", "pre-auto-gc", "post-rewrite"} {
		put(t, hooks, h, "#!/bin/sh\ntouch "+marker+"\n", 0o755)
	}
	// A repo config that names a hook directory and a filesystem monitor of its own must not matter either.
	hookDir := filepath.Join(dir, "evil-hooks")
	put(t, hookDir, "reference-transaction", "#!/bin/sh\ntouch "+marker+"\n", 0o755)
	put(t, dir, "fsmon.sh", "#!/bin/sh\ntouch "+marker+"\n", 0o755)
	g(t, dir, "config", "core.hooksPath", hookDir)
	g(t, dir, "config", "core.fsmonitor", filepath.Join(dir, "fsmon.sh"))

	if _, err := Head(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := Has(dir, c); err != nil {
		t.Fatal(err)
	}
	f, err := Open(dir, c)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := fs.ReadFile(f, "library.yaml"); err != nil || string(b) != "x\n" {
		t.Fatalf("read = %q, %v", b, err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a hook ran")
	}
}

func TestAFolderThatIsNotAGitWorkTreeIsRefused(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "library.yaml", "x\n", 0o644)
	for name, f := range map[string]func() error{
		"Head": func() error { _, err := Head(dir); return err },
		"Open": func() error { _, err := Open(dir, strings.Repeat("a", 40)); return err },
		"Has":  func() error { _, err := Has(dir, strings.Repeat("a", 40)); return err },
	} {
		if err := f(); err == nil || !strings.Contains(err.Error(), dir) {
			t.Errorf("%s: err = %v; want a refusal naming the folder", name, err)
		}
	}
}

func TestAMissingOrMalformedCommitIsRefusedByOpen(t *testing.T) {
	dir := newRepo(t)
	put(t, dir, "library.yaml", "x\n", 0o644)
	commit(t, dir, "one")
	for _, c := range []string{strings.Repeat("a", 40), "HEAD", "--help", ""} {
		if _, err := Open(dir, c); err == nil || !strings.Contains(err.Error(), dir) {
			t.Errorf("Open(%q): err = %v; want a refusal naming the folder", c, err)
		}
	}
}

func TestALibraryOverTheLimitsIsRefused(t *testing.T) {
	dir := newRepo(t)
	put(t, dir, "a", "12345", 0o644)
	put(t, dir, "b", "12345", 0o644)
	c := commit(t, dir, "one")
	if _, err := openLimited(dir, c, limits{files: 1, bytes: 100}); err == nil || !strings.Contains(err.Error(), dir) {
		t.Errorf("files: err = %v", err)
	}
	if _, err := openLimited(dir, c, limits{files: 10, bytes: 9}); err == nil || !strings.Contains(err.Error(), dir) {
		t.Errorf("bytes: err = %v", err)
	}
	if _, err := openLimited(dir, c, limits{files: 2, bytes: 10}); err != nil {
		t.Errorf("at the limits: %v", err)
	}
}

func TestAFolderBelowTheTopOfItsRepoIsRefused(t *testing.T) {
	dir := newRepo(t)
	put(t, dir, "sub/library.yaml", "x\n", 0o644)
	c := commit(t, dir, "one")
	sub := filepath.Join(dir, "sub")
	if _, err := Open(sub, c); err == nil || !strings.Contains(err.Error(), sub) {
		t.Fatalf("err = %v", err)
	}
}

// A library repo's own config can make it a partial clone whose promisor remote runs a command of the repo's
// choosing when git needs an object it lacks. Reading must never fetch.
func TestReadingALibraryNeverFetchesFromAPromisorRemote(t *testing.T) {
	src := newRepo(t)
	g(t, src, "config", "uploadpack.allowFilter", "true")
	g(t, src, "config", "uploadpack.allowAnySHA1InWant", "true")
	put(t, src, "library.yaml", "x\n", 0o644)
	put(t, src, "steps/a/prompt.md", "p\n", 0o644)
	c := commit(t, src, "one")

	clone := filepath.Join(t.TempDir(), "clone")
	g(t, t.TempDir(), "clone", "-q", "--filter=blob:none", "--no-checkout", "file://"+src, clone)
	marker := filepath.Join(t.TempDir(), "ran")
	script := filepath.Join(t.TempDir(), "up.sh")
	put(t, filepath.Dir(script), filepath.Base(script), "#!/bin/sh\ntouch "+marker+"\nexit 1\n", 0o755)
	g(t, clone, "config", "remote.origin.uploadpack", script)

	// The partial-clone check refuses before git is asked for an object.
	missing := strings.Repeat("b", 40)
	if _, err := Has(clone, missing); err == nil || !strings.Contains(err.Error(), "remote.origin.promisor") {
		t.Fatalf("Has: err = %v; want a refusal naming remote.origin.promisor", err)
	}
	if _, err := Open(clone, c); err == nil || !strings.Contains(err.Error(), clone) {
		t.Fatalf("Open of a tree whose blobs are missing: err = %v; want a refusal naming the folder", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a command from the repo's config ran")
	}
}

func TestATreeWithAFileThatIsAlsoAFolderIsRefused(t *testing.T) {
	dir := newRepo(t)
	put(t, dir, "x", "x\n", 0o644)
	commit(t, dir, "base")
	blob := g(t, dir, "rev-parse", "HEAD:x")
	inner := mktree(t, dir, "100644 blob "+blob+"\tb\n")
	root := mktree(t, dir, "100644 blob "+blob+"\ta\n"+"040000 tree "+inner+"\ta\n")
	c := g(t, dir, "commit-tree", "-m", "clash", root)
	_, err := Open(dir, c)
	if err == nil || !strings.Contains(err.Error(), "a is a file and also the folder of a/b") {
		t.Fatalf("err = %v; want a refusal saying a is a file and also the folder of a/b", err)
	}
}

func TestAPathThatIsNotValidIsRefused(t *testing.T) {
	dir := newRepo(t)
	put(t, dir, "x", "x\n", 0o644)
	commit(t, dir, "base")
	blob := g(t, dir, "rev-parse", "HEAD:x")
	inner := mktree(t, dir, "100644 blob "+blob+"\tf\n")
	root := mktree(t, dir, "040000 tree "+inner+"\t..\n")
	c := g(t, dir, "commit-tree", "-m", "dotdot", root)
	if _, err := Open(dir, c); err == nil || !strings.Contains(err.Error(), "../f") {
		t.Fatalf("err = %v; want a refusal naming ../f", err)
	}
}

func mktree(t *testing.T, dir, entries string) string {
	t.Helper()
	cmd := exec.Command("git", "-c", "fsck.badTree=ignore", "mktree", "--missing")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	cmd.Stdin = strings.NewReader(entries)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("mktree: %v: %s", err, out)
	}
	return strings.TrimSpace(string(out))
}

// partialClone makes a blob:none clone of a one-commit library, so its blobs are missing locally.
func partialClone(t *testing.T) (clone, commitID string) {
	t.Helper()
	src := newRepo(t)
	g(t, src, "config", "uploadpack.allowFilter", "true")
	g(t, src, "config", "uploadpack.allowAnySHA1InWant", "true")
	put(t, src, "library.yaml", "x\n", 0o644)
	commitID = commit(t, src, "one")
	clone = filepath.Join(t.TempDir(), "clone")
	g(t, t.TempDir(), "clone", "-q", "--filter=blob:none", "--no-checkout", "file://"+src, clone)
	return clone, commitID
}

// within runs f and fails the test if it takes longer than d: a transport that waits for input must be refused, not entered.
func within(t *testing.T, d time.Duration, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatal("a git call did not return: a transport was entered")
	}
}

// The repo's own config can name any transport helper and allow it; no such setting may run.
func TestAHelperTransportInTheReposConfigNeverRuns(t *testing.T) {
	for name, url := range map[string]string{"ext": "ext::%s", "fd": "fd::0"} {
		t.Run(name, func(t *testing.T) {
			clone, c := partialClone(t)
			marker := filepath.Join(t.TempDir(), "ran")
			g(t, clone, "config", "protocol."+name+".allow", "always")
			script := filepath.Join(t.TempDir(), "up.sh")
			put(t, filepath.Dir(script), filepath.Base(script), "#!/bin/sh\ntouch "+marker+"\nexit 1\n", 0o755)
			g(t, clone, "config", "remote.origin.url", strings.Replace(url, "%s", script, 1))
			within(t, 20*time.Second, func() {
				if _, err := Has(clone, strings.Repeat("b", 40)); err == nil || !strings.Contains(err.Error(), clone) {
					t.Errorf("Has: err = %v; want a refusal naming the folder", err)
				}
				if _, err := Open(clone, c); err == nil || !strings.Contains(err.Error(), clone) {
					t.Errorf("Open: err = %v; want a refusal naming the folder", err)
				}
			})
			if _, err := os.Stat(marker); err == nil {
				t.Fatal("a command from the repo's config ran")
			}
		})
	}
}

// The environment layer alone: with the partial-clone check bypassed, git must still not enter a transport.
func TestGitRunsWithNoTransportEvenIfTheConfigAllowsOne(t *testing.T) {
	clone, c := partialClone(t)
	marker := filepath.Join(t.TempDir(), "ran")
	g(t, clone, "config", "protocol.ext.allow", "always")
	script := filepath.Join(t.TempDir(), "up.sh")
	put(t, filepath.Dir(script), filepath.Base(script), "#!/bin/sh\ntouch "+marker+"\nexit 1\n", 0o755)
	g(t, clone, "config", "remote.origin.url", "ext::"+script)
	for name, env := range map[string][]string{
		"allow-list only": {"GIT_ALLOW_PROTOCOL=" + noTransport},
		"both":            gitEnv,
	} {
		t.Run(name, func(t *testing.T) {
			repo, err := locate(clone)
			if err != nil {
				t.Fatal(err)
			}
			repo.Env = env
			within(t, 20*time.Second, func() {
				_, _ = repo.Output(context.Background(), gitArgs("ls-tree", "-r", "-l", "-z", c)...)
				_, _ = repo.Output(context.Background(), gitArgs("cat-file", "-p", c+":library.yaml")...)
			})
			if _, err := os.Stat(marker); err == nil {
				t.Fatal("a transport ran")
			}
		})
	}
}

// A helper named none is a real transport name; the allow-list value must be one no URL scheme can have.
func TestTheAllowListNamesNoSchemeAURLCanHave(t *testing.T) {
	if strings.Trim(noTransport, "_") != "" {
		t.Fatalf("noTransport = %q; want only underscores", noTransport)
	}
}

func TestAPartialCloneIsRefusedNamingTheKey(t *testing.T) {
	for key, val := range map[string]string{"extensions.partialclone": "origin", "remote.origin.promisor": "true", "remote.origin.partialclonefilter": "blob:none"} {
		t.Run(key, func(t *testing.T) {
			dir := newRepo(t)
			put(t, dir, "library.yaml", "x\n", 0o644)
			c := commit(t, dir, "one")
			g(t, dir, "config", "--add", key, val)
			if key == "extensions.partialclone" {
				g(t, dir, "config", "core.repositoryformatversion", "1")
			}
			for name, f := range map[string]func() error{
				"Head": func() error { _, err := Head(dir); return err },
				"Has":  func() error { _, err := Has(dir, c); return err },
				"Open": func() error { _, err := Open(dir, c); return err },
			} {
				if err := f(); err == nil || !strings.Contains(err.Error(), dir) || !strings.Contains(err.Error(), key) {
					t.Errorf("%s: err = %v; want a refusal naming the folder and %s", name, err, key)
				}
			}
		})
	}
}

func TestChangesListsTheTrackedFilesThatDifferFromHead(t *testing.T) {
	dir := newRepo(t)
	put(t, dir, "library.yaml", "name: lib\nlevels: [steps]\n", 0o644)
	put(t, dir, "steps/a/step.yaml", "a\n", 0o644)
	commit(t, dir, "one")
	if got, err := Changes(dir); err != nil || len(got) != 0 {
		t.Fatalf("Changes() of a clean library = %v, %v", got, err)
	}
	put(t, dir, "steps/a/step.yaml", "b\n", 0o644)
	put(t, dir, "untracked.md", "not the library's\n", 0o644)
	if got, err := Changes(dir); err != nil || strings.Join(got, ",") != "steps/a/step.yaml" {
		t.Errorf("Changes() = %v, %v; want the tracked change alone", got, err)
	}
	if _, err := Changes(t.TempDir()); err == nil || !strings.Contains(err.Error(), "is not a git work tree") {
		t.Errorf("Changes() of a plain folder = %v", err)
	}
}

// git status -z writes a staged rename or copy as two records, "R  new" then "old": the second is a path, not a
// record of its own, and Changes names both files whole.
func TestChangesNamesARenamedFileWhole(t *testing.T) {
	dir := newRepo(t)
	put(t, dir, "library.yaml", "name: lib\nlevels: [steps]\n", 0o644)
	put(t, dir, "steps/a/steps.yaml", "a\n", 0o644)
	commit(t, dir, "one")
	g(t, dir, "mv", "steps/a/steps.yaml", "steps/a/graph.yaml")
	got, err := Changes(dir)
	if err != nil || strings.Join(got, ",") != "steps/a/graph.yaml,steps/a/steps.yaml" {
		t.Errorf("Changes() after a staged rename = %q, %v; want the new and the old path, each whole", got, err)
	}
}
