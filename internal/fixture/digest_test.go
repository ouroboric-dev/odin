package fixture

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDigest(t *testing.T) {
	make := func(gitNoise string) string {
		dir := t.TempDir()
		proj := filepath.Join(dir, "proj")
		if err := os.MkdirAll(proj, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(proj, "a.txt"), []byte("one"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := buildRepo(proj, []commit{{Message: "first", Files: []string{"a.txt"}}}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(proj, ".git", "noise"), []byte(gitNoise), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	digest := func(dir string) string {
		d, err := Digest(dir)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	a, b := make("x"), make("yy")
	if digest(a) != digest(b) {
		t.Error("two folders that differ only in the raw bytes of .git have different digests")
	}
	if err := os.WriteFile(filepath.Join(b, "proj", "a.txt"), []byte("onf"), 0o644); err != nil {
		t.Fatal(err)
	}
	if digest(a) == digest(b) {
		t.Error("a one-byte change outside .git leaves the digest as it was")
	}
}

func TestDigestOfARepositoryWithNoCommit(t *testing.T) {
	dir := t.TempDir()
	proj := filepath.Join(dir, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := buildRepo(proj, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := Digest(dir); err != nil {
		t.Fatal(err)
	}
}
