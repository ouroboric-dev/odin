package realm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ouroboric-dev/odin/internal/git"
)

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
func hashCommitted(gitDir, top, prefix, dir string, lim limits) (string, error) {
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
		return "", fmt.Errorf("%s: %s differs from the committed realm; commit it or undo it, since a run reads the folder and the realm's hash is of the commit", dir, strings.Join(names, ", "))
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
	// Files are named from the folder. The folder walk visits a folder's entries in name order, so "a/b" comes
	// before "a.b".
	name := func(b git.Entry) string { return strings.TrimPrefix(b.Name, prefix) }
	slices.SortFunc(blobs, func(a, b git.Entry) int {
		return slices.Compare(strings.Split(name(a), "/"), strings.Split(name(b), "/"))
	})
	h := sha256.New()
	err = repo.ReadBlobs(ctx, blobs, func(b git.Entry, data []byte) error {
		mode := "file"
		if b.Mode == "100755" {
			mode = "exec"
		}
		fmt.Fprintf(h, "%s\x00%s\x00%d\x00", mode, name(b), b.Size)
		h.Write(data)
		return nil
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
