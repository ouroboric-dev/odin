package realm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/ouroboric-dev/odin/internal/git"
)

// An UncommittedError refuses a realm in a git work tree that has changes to the files Names.
type UncommittedError struct {
	Dir   string
	Names []string
}

func (e *UncommittedError) Error() string {
	return fmt.Sprintf("%s: %s differs from the committed realm; commit it or undo it, since a run reads the folder and the realm's hash is of the commit", e.Dir, strings.Join(e.Names, ", "))
}

// hashCommitted hashes a realm folder in a git work tree from its committed files at HEAD, read with
// ls-tree and cat-file as the snapshot export reads them, in the format and order the folder walk uses, so a
// clean checkout hashes as it did before. gitDir is the repo's git dir, top its work tree's top, and prefix
// the folder's path from top with a trailing slash ("" when the folder is the top): only the files under the
// folder count, named relative to it, and a change to a file elsewhere in the repo does not matter. A folder
// with no committed file is refused, not hashed as an empty one. A run reads the realm from its folder, so
// a tracked file that differs from HEAD is refused: it would be read but not hashed. A committed symlink, or any entry that is not
// a regular file, is refused as in a plain folder.
//
// Odin does not write the realm repo's .git/config, so the repo is read through internal/git's committed-tree
// reader (git.Foreign, shared with internal/library): a partial clone is refused, naming the folder and the key,
// and every git call, the dirty check's included, runs with no transport allowed, so it can never fetch.
func hashCommitted(gitDir, top, prefix, dir string, lim limits, f each) (string, error) {
	ctx := context.Background()
	repo, err := git.OpenForeign(ctx, gitDir, top)
	var pc *git.PartialCloneError
	if errors.As(err, &pc) {
		return "", fmt.Errorf("%s is in a partial clone (its config sets %s); a realm is hashed from a commit its repo holds in full, and git would fetch what it lacks by running the repo's own transport", dir, pc.Key)
	}
	if err != nil {
		return "", err
	}
	// A pathspec of "" would match nothing; the top is ".".
	spec := strings.TrimSuffix(prefix, "/")
	if spec == "" {
		spec = "."
	}
	// The reader puts --no-optional-locks before the subcommand: a plain status refreshes the index and writes it
	// back, taking index.lock, and a person may be running git add in this repo while a run or the graph editor asks.
	changed, err := repo.Output(ctx, "status", "--porcelain", "-z", "--untracked-files=no", "--", ":(literal)"+spec)
	if err != nil {
		return "", err
	}
	if len(changed) > 0 {
		var names []string
		for _, rec := range bytes.Split(changed, []byte{0}) {
			if len(rec) > 3 {
				names = append(names, string(rec[3:]))
			}
		}
		return "", &UncommittedError{Dir: dir, Names: names}
	}
	blobs, err := repo.Tree(ctx, "HEAD", spec, git.Limits{Files: lim.files, Bytes: lim.bytes})
	var me *git.ModeError
	var pe *git.PathError
	var le *git.LimitError
	switch {
	case errors.As(err, &me) && me.Mode == "120000":
		return "", fmt.Errorf("%s/%s is a symlink; a realm holds its own files and folders, and a link could lead out of it", dir, me.Name)
	case errors.As(err, &me):
		return "", fmt.Errorf("%s/%s is a git entry of mode %s, not a regular file", dir, me.Name, me.Mode)
	case errors.As(err, &pe):
		return "", fmt.Errorf("%s: %q is not a path a realm may hold", dir, pe.Name)
	case errors.As(err, &le) && le.Bytes:
		return "", fmt.Errorf("%s holds more than %d bytes; a realm is text and small, so this is not one", dir, le.Limit)
	case errors.As(err, &le):
		return "", fmt.Errorf("%s holds more than %d files; a realm is a few hundred small ones, so this is not one", dir, le.Limit)
	case err != nil:
		return "", err
	}
	if len(blobs) == 0 {
		return "", fmt.Errorf("%s: none of its files is committed (untracked or git-ignored files are not part of a realm's hash); "+
			"commit them", dir)
	}
	name := func(b git.Entry) string { return strings.TrimPrefix(b.Name, prefix) } // from the folder
	slices.SortFunc(blobs, func(a, b git.Entry) int { return walkOrder(name(a), name(b)) })
	h := sha256.New()
	err = repo.ReadBlobs(ctx, blobs, func(b git.Entry, data []byte) error {
		return add(h, f, name(b), b.Mode == "100755", data)
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// walkOrder compares two paths as the folder walk visits them, a folder's entries in name order, so "a/b" comes before "a.b".
func walkOrder(a, b string) int { return slices.Compare(strings.Split(a, "/"), strings.Split(b, "/")) }

// hashOnDisk hashes the files of the folder dir that its git index has, and those of more that are there, as they are on disk.
func hashOnDisk(dir string, more Files, lim limits, f each) (string, error) {
	ctx := context.Background()
	out, err := git.ForeignOutput(ctx, dir, "ls-files", "-z", "--cached", "--", ".")
	if err != nil {
		return "", err
	}
	names := slices.Collect(maps.Keys(more))
	for _, name := range strings.Split(string(out), "\x00") {
		if name != "" {
			names = append(names, name)
		}
	}
	slices.SortFunc(names, walkOrder)
	h := sha256.New()
	var files, size int64
	for _, name := range slices.Compact(names) {
		file := filepath.Join(dir, filepath.FromSlash(name))
		info, err := os.Lstat(file)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			continue
		} else if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("%s is not a regular file", file)
		}
		if files, size = files+1, size+info.Size(); files > lim.files || size > lim.bytes {
			return "", fmt.Errorf("%s holds more than %d files or %d bytes; a realm is text and small, so this is not one", dir, lim.files, lim.bytes)
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return "", err
		}
		if err := add(h, f, name, info.Mode()&0o111 != 0, data); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
