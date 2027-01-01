package run

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

func markSetup(dir string) *Setup {
	return &Setup{Config: &schema.Factory{Budget: schema.Budget{Journal: dir}}}
}

// Runs that start at once make one key: the first under the name stays, and each reads that one.
func TestOneKeyForRunsThatStartAtOnce(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "journal")
	keys := make([][]byte, 60)
	var each sync.WaitGroup
	for i := range keys {
		each.Go(func() {
			key, trouble := markSetup(dir).markKey(true)
			if trouble != "" {
				t.Error(trouble)
			}
			keys[i] = key
		})
	}
	each.Wait()
	for _, key := range keys {
		if len(key) != 32 || !bytes.Equal(key, keys[0]) {
			t.Fatal("two runs have two keys, or one that is not whole")
		}
	}
	left, err := os.ReadDir(dir)
	if err != nil || len(left) != 1 {
		t.Errorf("the folder has %v, %v", left, err)
	}
	for path, mode := range map[string]os.FileMode{filepath.Join(dir, markKeyFile): 0o600, dir: 0o700} {
		if i, err := os.Stat(path); err != nil || i.Mode().Perm() != mode {
			t.Errorf("%s: %v, %v", path, i, err)
		}
	}
}

// A key that is not as ygg makes it is not used and not replaced, and it stops no run.
func TestAKeyThatIsNotAsItShouldBe(t *testing.T) {
	t.Parallel()
	whole := bytes.Repeat([]byte("k"), 32)
	write := func(b []byte, mode os.FileMode) func(*testing.T, string) {
		return func(t *testing.T, path string) {
			if err := os.WriteFile(path, b, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, mode); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, c := range map[string]struct {
		make func(*testing.T, string)
		want string
	}{
		"empty":              {write(nil, 0o600), "is not whole"},
		"half":               {write(whole[:16], 0o600), "is not whole"},
		"too long":           {write(append(whole, 'k'), 0o600), "is not whole"},
		"unreadable":         {write(whole, 0), "cannot be read"},
		"readable by others": {write(whole, 0o604), "is open to other users"},
		"writable by others": {write(whole, 0o620), "is open to other users"},
		"a folder": {func(t *testing.T, path string) {
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		}, "is no plain file"},
		"a link": {func(t *testing.T, path string) {
			other := filepath.Join(t.TempDir(), "other")
			write(whole, 0o600)(t, other)
			if err := os.Symlink(other, path); err != nil {
				t.Fatal(err)
			}
		}, "is a link"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			path := filepath.Join(dir, markKeyFile)
			c.make(t, path)
			before, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, create := range []bool{false, true} {
				key, trouble := markSetup(dir).markKey(create)
				if key != nil || !strings.Contains(trouble, path+" "+c.want) || !strings.Contains(trouble, "Remove it, and ygg makes another.") {
					t.Errorf("a key of %d bytes, and %q", len(key), trouble)
				}
			}
			after, err := os.Lstat(path)
			if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() || before.Size() != after.Size() {
				t.Errorf("the file was %v and is %v, %v", before, after, err)
			}

			config := func(url string) string {
				return strings.Replace(strings.Replace(twoCapped, "per_day:", "journal: "+dir+"\n  per_day:", 1), "http://127.0.0.1:18081/v1", url, 1)
			}
			p := startPlaced(t, config("http://127.0.0.1:18081/v1"), &schema.Serve{Default: []string{"claude", "rack"}}, nil)
			if n := strings.Count(p.said, path); n != 1 || !strings.Contains(p.said, "ygg cannot tell") {
				t.Errorf("the start says it %d times: %s", n, p.said)
			}
			moved, _, err := p.resume(t, config("https://cloud.example/v1"))
			if err != nil || strings.Count(moved, "ygg cannot tell") != 1 || strings.Count(moved, path) != 1 {
				t.Errorf("the resume says %q, %v", moved, err)
			}
			// Once the person did what the line says, the run says what it missed, and has marks from then on.
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if moved, _, err := p.resume(t, config("https://cloud.example/v1")); err != nil || !strings.Contains(moved, "since the run could not record them") {
				t.Errorf("without the file the resume says %q, %v", moved, err)
			}
			if moved, _, err := p.resume(t, config("https://cloud.example/v1")); err != nil || moved != "" {
				t.Errorf("a last resume says %q, %v", moved, err)
			}
			if strings.Contains(p.ledger(t), path) {
				t.Errorf("the ledger names the file:\n%s", p.ledger(t))
			}
		})
	}
	t.Run("another user's", func(t *testing.T) {
		t.Parallel()
		if why := keyTrouble(0o600, 1, 2); why != "belongs to another user" {
			t.Errorf("%q", why)
		}
	})
	t.Run("a folder that takes no file", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if err := os.Chmod(dir, 0o500); err != nil { //nolint:gosec // a folder
			t.Fatal(err)
		}
		key, trouble := markSetup(dir).markKey(true)
		if key != nil || !strings.Contains(trouble, filepath.Join(dir, markKeyFile)+" could not be made") || !strings.Contains(trouble, "permission denied") {
			t.Errorf("a key of %d bytes, and %q", len(key), trouble)
		}
	})
}

// The marks that the run has are kept while its key cannot be used, so that the first resume with the key compares them.
func TestTheMarksOutliveAKeyThatCannotBeUsed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, markKeyFile)
	config := func(url string) string {
		return strings.Replace(strings.Replace(twoCapped, "per_day:", "journal: "+dir+"\n  per_day:", 1), "http://127.0.0.1:18081/v1", url, 1)
	}
	p := startPlaced(t, config("http://127.0.0.1:18081/v1"), &schema.Serve{Default: []string{"claude", "rack"}}, nil)
	if err := os.Chmod(path, 0o644); err != nil { //nolint:gosec // the case
		t.Fatal(err)
	}
	if moved, _, err := p.resume(t, config("https://cloud.example/v1")); err != nil || !strings.Contains(moved, "is open to other users") || strings.Contains(moved, "is not as it was") {
		t.Errorf("the resume says %q, %v", moved, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if moved, _, err := p.resume(t, config("https://cloud.example/v1")); err != nil || !strings.Contains(moved, "it has another address") {
		t.Errorf("the next resume says %q, %v", moved, err)
	}
}
