package lock

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestTakeThereMakesNothing(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "gone")
	path := filepath.Join(dir, "x.lock")
	if _, err := TakeThere(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("TakeThere() with no folder = %v", err)
	}
	if _, err := os.Lstat(dir); err == nil {
		t.Fatal("the folder was made")
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := TakeThere(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("TakeThere() with no file = %v", err)
	}
	if _, err := os.Lstat(path); err == nil {
		t.Fatal("the file was made")
	}
	release, err := Take(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := TakeThere(path); !errors.Is(err, ErrHeld) {
		t.Errorf("TakeThere() of a held lock = %v", err)
	}
	release()
	release, err = TakeThere(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Take(path); !errors.Is(err, ErrHeld) {
		t.Errorf("Take() while TakeThere holds it = %v", err)
	}
	release()
	link := filepath.Join(dir, "link.lock")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := TakeThere(link); err == nil {
		t.Error("TakeThere() took a link")
	}
	linked := filepath.Join(t.TempDir(), "folder")
	if err := os.Symlink(dir, linked); err != nil {
		t.Fatal(err)
	}
	if _, err := TakeThere(filepath.Join(linked, "x.lock")); err == nil {
		t.Error("TakeThere() took a lock in a folder that is a link")
	}
}
