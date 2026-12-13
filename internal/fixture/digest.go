package fixture

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Digest is the SHA-256, in hex, of the folder dir's sorted (slash path, bytes) pairs: what a generation's golden
// test compares. File modes are not hashed. Of proj/.git it hashes not the files, whose bytes vary with the git
// version (index, packing), but one pair, (proj/.git, the output of git log --all --format='%H %T'), the commit and
// tree ids, which do not; that text is empty when the repository has no commit.
func Digest(dir string) (string, error) {
	type pair struct {
		path string
		data []byte
	}
	var pairs []pair
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		switch {
		case rel == "proj/.git":
			log, err := commitIDs(p)
			if err != nil {
				return err
			}
			pairs = append(pairs, pair{rel, []byte(log)})
			return filepath.SkipDir
		case d.IsDir():
			return nil
		case !d.Type().IsRegular():
			return fmt.Errorf("%s is not a regular file", rel)
		}
		data, err := os.ReadFile(p)
		pairs = append(pairs, pair{rel, data})
		return err
	})
	if err != nil {
		return "", err
	}
	slices.SortFunc(pairs, func(a, b pair) int { return strings.Compare(a.path, b.path) })
	h := sha256.New()
	for _, p := range pairs {
		fmt.Fprintf(h, "%d %s\n%d\n", len(p.path), p.path, len(p.data))
		h.Write(p.data)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// commitIDs is what git log --all --format='%H %T' prints in the repository whose .git folder is gitDir, or "" when
// it has no commit.
func commitIDs(gitDir string) (string, error) {
	cmd := gitCommand(filepath.Dir(gitDir), "log", "--all", "--format=%H %T")
	out, err := cmd.CombinedOutput()
	if err != nil {
		if s := string(out); strings.Contains(s, "does not have any commits") || strings.Contains(s, "bad default revision") {
			return "", nil
		}
		return "", fmt.Errorf("git log in %s: %w\n%s", gitDir, err, out)
	}
	return string(out), nil
}
