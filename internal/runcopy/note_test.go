package runcopy

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ouroboric-dev/odin/internal/tree"
)

// A copy.json that is no regular file, or has no end, is refused at once: a reader of a named pipe would wait for ever.
func TestOnlyAFileIsANote(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		put  func(t *testing.T, note string)
		word string
	}{
		"a named pipe": {func(t *testing.T, note string) {
			if err := syscall.Mkfifo(note, 0o600); err != nil {
				t.Fatal(err)
			}
		}, "regular file"},
		"a folder": {func(t *testing.T, note string) {
			if err := os.Mkdir(note, 0o755); err != nil {
				t.Fatal(err)
			}
		}, "regular file"},
		"a link to a note": {func(t *testing.T, note string) {
			if err := os.Symlink(filepath.Join("..", runID+"-aside"), note); err != nil {
				t.Fatal(err)
			}
		}, "regular file"},
		"a file without end": {func(t *testing.T, note string) {
			if err := os.WriteFile(note, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Truncate(note, tree.MaxNote+1); err != nil {
				t.Fatal(err)
			}
		}, "MB"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			work := t.TempDir()
			dir := noted(t, work, "/p", runID)
			inPlace(t, dir, runID)
			note := filepath.Join(Root(work, runID), File)
			if err := os.Rename(note, Root(work, runID)+"-aside"); err != nil {
				t.Fatal(err)
			}
			c.put(t, note)
			for what, read := range map[string]func() string{
				"FindRun": func() string {
					_, err := FindRun(work, t.TempDir(), true, runID)
					return errorText(err)
				},
				"RunsOf": func() string {
					_, unread, err := RunsOf(work, t.TempDir())
					if err != nil || len(unread) != 1 {
						return ""
					}
					return errorText(unread[0].Err)
				},
				"Look": func() string {
					s, err := Look(t.Context(), work, time.Now())
					if err != nil || len(s.Damaged) != 1 {
						return ""
					}
					return File + c.word
				},
			} {
				got := make(chan string, 1)
				go func() { got <- read() }()
				select {
				case text := <-got:
					if !strings.Contains(text, File) || !strings.Contains(text, c.word) {
						t.Errorf("%s: %q does not name %s and %q", what, text, File, c.word)
					}
				case <-time.After(5 * time.Second):
					t.Errorf("%s still waits", what)
					if f, err := os.OpenFile(note, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil { // it ends
						_ = f.Close()
					}
				}
			}
		})
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// What ygg would refuse to read it refuses to write.
func TestANoteThatIsTooLargeIsNotMade(t *testing.T) {
	t.Parallel()
	c := Copy{Version: 1, Run: runID, Project: "/p", Name: "p", Leaves: map[string]Leaf{}, Tips: []string{strings.Repeat("0", tree.MaxNote)}}
	if _, err := c.encode(); err == nil || !strings.Contains(err.Error(), "MB") {
		t.Errorf("%v, want a refusal that names the size", err)
	}
}
