package waiter

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ouroboric-dev/odin/internal/lock"
)

// No file is made, not even for a moment, for work that nobody does or in a folder that is being removed: a file that is
// made and removed again changes the time of the folder.
func TestAStopMakesNoFileForNobody(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ working, gone bool }{"nobody works": {false, false}, "the run is gone": {true, true}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			names := []string{lockFile}
			if c.working {
				names = append(names, workLock)
			}
			for _, name := range names {
				release, err := lock.Take(filepath.Join(f.dir, name))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(release)
			}
			put(t, filepath.Join(f.dir, mailboxLock), "")
			held, err := lock.Take(filepath.Join(f.dir, mailboxLock)) // the sender looks at nothing until it is free
			if err != nil {
				t.Fatal(err)
			}
			free := held
			defer func() { free() }()
			ctx, cancel := context.WithCancel(context.Background())
			result := make(chan error, 1)
			free()
			go func() {
				_, err := Send(ctx, f.dir, Answer{Verb: "approve"}, io.Discard, io.Discard, 200*time.Millisecond)
				result <- err
			}()
			until(t, "answer", func() bool { return usable(filepath.Join(f.dir, answerFile)) })
			gone := []string{answerFile}
			if c.gone {
				gone = append(gone, runFile)
			}
			free = func() {}
			for _, name := range gone {
				if err := os.Remove(filepath.Join(f.dir, name)); err != nil {
					t.Fatal(err)
				}
			}
			old := time.Now().Add(-time.Hour).Truncate(time.Second)
			if err := os.Chtimes(f.dir, old, old); err != nil {
				t.Fatal(err)
			}
			cancel()
			if err := <-result; !errors.Is(err, ErrMaybeTaken) {
				t.Errorf("Send() = %v", err)
			}
			if info, err := os.Stat(f.dir); err != nil || !info.ModTime().Equal(old) {
				t.Errorf("a file was made in the folder (%v)", err)
			}
		})
	}
}

// Two signals between two looks: an answer that is still pending is taken back all the same.
func TestTwoSignalsAtOnceTakeAPendingAnswerBack(t *testing.T) {
	t.Parallel()
	for range 20 {
		f := newFake(t)
		put(t, filepath.Join(f.dir, mailboxLock), "")
		release, err := lock.Take(filepath.Join(f.dir, lockFile)) // it waits, and does not react
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		letGo := make(chan struct{})
		_, err = Send(ctx, f.dir, Answer{Verb: "approve"}, io.Discard, io.Discard, poll, Notice{Say: func(bool) { cancel(); close(letGo) }, LetGo: letGo})
		release()
		if _, there := os.Lstat(filepath.Join(f.dir, answerFile)); there == nil || !errors.Is(err, ErrNotTaken) {
			t.Fatalf("Send() = %v, and the answer is pending: %t", err, there == nil)
		}
	}
}
