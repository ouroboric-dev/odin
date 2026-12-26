package runcopy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/git"
)

// Only a regular file is read. A repository that lacks the file's contents says what to run, and fetches nothing.
func TestFileAt(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		out, err := git.Run(t.Context(), dir, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	run("init", "-q", "-b", "main")
	files := []struct {
		name string
		make func(path string) error
		want string // "" for no regular file
	}{
		{"go.mod", func(p string) error { return os.WriteFile(p, []byte("module a\n"), 0o644) }, "module a\n"},
		{"program", func(p string) error { return os.WriteFile(p, []byte("module b\n"), 0o755) }, "module b\n"},
		{"link", func(p string) error { return os.Symlink("go.mod", p) }, ""},
		{"folder", func(p string) error { return os.Mkdir(p, 0o755) }, ""},
		{"folder/file", func(p string) error { return os.WriteFile(p, []byte("module c\n"), 0o644) }, "module c\n"},
	}
	for _, f := range files {
		if err := f.make(filepath.Join(dir, f.name)); err != nil {
			t.Fatal(err)
		}
	}
	run("add", "-A")
	run("commit", "-q", "-m", "files")
	pin := Pin{Commit: run("rev-parse", "HEAD"), GitDir: filepath.Join(dir, ".git")}
	for _, f := range files {
		if got, err := pin.FileAt(t.Context(), f.name); err != nil || string(got) != f.want {
			t.Errorf("FileAt(%s) = %q, %v; want %q", f.name, got, err, f.want)
		}
	}
	if got, err := pin.FileAt(t.Context(), "none"); err != nil || got != nil {
		t.Errorf("FileAt(none) = %q, %v; want nothing", got, err)
	}

	size := int64(len(files[0].want))
	if got, err := pin.FileWithin(t.Context(), pin.Commit, "go.mod", size); err != nil || string(got) != files[0].want {
		t.Errorf("FileWithin(go.mod) = %q, %v", got, err)
	}
	if _, err := pin.FileWithin(t.Context(), pin.Commit, "go.mod", size-1); !errors.Is(err, ErrFileTooLarge) {
		t.Errorf("FileWithin(go.mod) of one byte too many = %v", err)
	}
	for _, name := range []string{"none", "link", "folder"} {
		if _, err := pin.FileWithin(t.Context(), pin.Commit, name, 100); !errors.Is(err, ErrNoFile) {
			t.Errorf("FileWithin(%s) = %v", name, err)
		}
	}

	blob := run("rev-parse", "HEAD:go.mod")
	run("config", "remote.origin.promisor", "true")
	run("config", "remote.origin.url", "https://example.invalid/a.git")
	if err := os.Remove(filepath.Join(dir, ".git", "objects", blob[:2], blob[2:])); err != nil {
		t.Fatal(err)
	}
	_, err := pin.FileAt(t.Context(), "go.mod")
	if err == nil || !strings.Contains(err.Error(), "partial clone") || !strings.Contains(err.Error(), "git fetch --refetch --no-filter origin") {
		t.Errorf("FileAt(go.mod) = %v, want an error that says what to run", err)
	}
}
