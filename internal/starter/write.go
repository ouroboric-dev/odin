package starter

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/ouroboric-dev/odin/internal/git"
)

// Options says how Write treats a file that exists.
type Options struct {
	Replace bool // overwrite a file that differs from the plan, when git tracks it with no change to commit
	DryRun  bool // write nothing; say what would be written
}

// Action is what Write did, or would do, with one file: the word `ygg project init` prints before its path.
type Action string

// The actions.
const (
	Wrote        Action = "wrote"         // it was missing
	Kept         Action = "kept"          // it exists: the same as the plan, or different and not to be replaced
	Replaced     Action = "replaced"      // it differed, and Replace overwrote it
	Merged       Action = "merged"        // the .gitignore: lines it lacked were appended
	WouldWrite   Action = "would write"   // DryRun: it is missing
	WouldReplace Action = "would replace" // DryRun with Replace: it differs
	WouldMerge   Action = "would merge"   // DryRun: the .gitignore lacks lines
)

// Result is what Write did with one file.
type Result struct {
	Path   string // from the umbrella, slash-separated
	Action Action
	Added  int // Merged and WouldMerge: how many lines were, or would be, appended
}

// Written counts the results that wrote a file, or would have.
func Written(res []Result) int {
	n := 0
	for _, r := range res {
		if r.Action != Kept {
			n++
		}
	}
	return n
}

// step is one file of Write and what to do with it.
type step struct {
	file   File
	action Action
	added  int
}

// Write writes files into the umbrella at dir, in the order given, and returns what it did with each. A missing file
// is written (mode 0644, its folders made); a file that exists is kept, unless opt.Replace and it differs from the
// plan, when it is replaced. The umbrella's .gitignore is the exception, in every mode: it is merged by lines
// (MergeLines), the plan's lines the file lacks appended, its own lines kept, and never replaced. A file the same as the plan is kept even with opt.Replace. Write stages and commits
// nothing.
//
// It checks every file before it writes any, and refuses, writing nothing: a path that is not a clean relative
// slash path inside the umbrella; a path with a .git segment, in any case; two files, or a file and an entry on
// disk, whose paths differ only in case (one file on a case-insensitive file system); a symlink anywhere on the way
// from dir to the file; a file that exists and is not a regular file; and, under opt.Replace, a file to replace that
// git does not track, ignores, or tracks with a change staged or not, in the file's own repo (File.Repo).
func Write(ctx context.Context, dir string, files []File, opt Options) ([]Result, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	// Every read and write goes through the umbrella's os.Root as well, so none can leave it.
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	steps := make([]step, 0, len(files))
	folded := map[string]string{} // a path or folder of the plan, lower-cased: the path as planned
	for _, f := range files {
		if err := checkPath(f); err != nil {
			return nil, err
		}
		segs := strings.Split(f.Path, "/")
		for i := range segs {
			p := strings.Join(segs[:i+1], "/")
			low := strings.ToLower(p)
			if other, ok := folded[low]; ok && other != p {
				return nil, fmt.Errorf("refusing %s and %s: their paths differ only in case, and are one file on a case-insensitive file system", other, p)
			}
			folded[low] = p
		}
		abs := filepath.Join(root, filepath.FromSlash(f.Path))
		if err := noSymlinks(root, abs); err != nil {
			return nil, fmt.Errorf("refusing to write %s: %w", f.Path, err)
		}
		if err := caseOnDisk(root, f.Path); err != nil {
			return nil, err
		}
		if f.Repo == "" && f.Path == IgnorePath {
			st, err := mergeIgnore(r, f, opt)
			if err != nil {
				return nil, err
			}
			steps = append(steps, st)
			continue
		}
		action, err := decide(ctx, r, root, f, opt)
		if err != nil {
			return nil, err
		}
		steps = append(steps, step{file: f, action: action})
	}
	res := make([]Result, 0, len(steps))
	for _, s := range steps {
		if s.action == Wrote || s.action == Replaced || s.action == Merged {
			rel := filepath.FromSlash(s.file.Path)
			if err := r.MkdirAll(filepath.Dir(rel), 0o755); err != nil {
				return res, err
			}
			if err := r.WriteFile(rel, s.file.Data, 0o644); err != nil {
				return res, err
			}
		}
		res = append(res, Result{Path: s.file.Path, Action: s.action, Added: s.added})
	}
	return res, nil
}

// mergeIgnore plans the umbrella's .gitignore: a missing one is written as rendered; an existing one gets the
// rendered lines it lacks appended (MergeLines), whatever opt.Replace says, since a merge removes nothing.
func mergeIgnore(r *os.Root, f File, opt Options) (step, error) {
	rel := filepath.FromSlash(f.Path)
	st, err := r.Lstat(rel)
	if errors.Is(err, fs.ErrNotExist) {
		if opt.DryRun {
			return step{file: f, action: WouldWrite}, nil
		}
		return step{file: f, action: Wrote}, nil
	}
	if err != nil {
		return step{}, err
	}
	if !st.Mode().IsRegular() {
		return step{}, fmt.Errorf("refusing to write %s: it exists and is not a regular file", f.Path)
	}
	have, err := r.ReadFile(rel)
	if err != nil {
		return step{}, err
	}
	merged, added := MergeLines(have, string(f.Data))
	if len(added) == 0 {
		return step{file: f, action: Kept}, nil
	}
	f.Data = merged
	if opt.DryRun {
		return step{file: f, action: WouldMerge, added: len(added)}, nil
	}
	return step{file: f, action: Merged, added: len(added)}, nil
}

// checkPath refuses a file whose path is outside the umbrella, inside a .git folder, or outside its own repo.
func checkPath(f File) error {
	p := f.Path
	if p == "" || p == "." || !fs.ValidPath(p) || strings.Contains(p, `\`) {
		return fmt.Errorf("refusing to write %q: it is not a path inside the umbrella", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if strings.EqualFold(seg, ".git") {
			return fmt.Errorf("refusing to write %s: it is inside a .git folder", p)
		}
	}
	if f.Repo != "" && (!fs.ValidPath(f.Repo) || !strings.HasPrefix(p, f.Repo+"/")) {
		return fmt.Errorf("refusing to write %s: it is not inside its repo %s", p, f.Repo)
	}
	return nil
}

// caseOnDisk refuses a path one of whose parts differs only in case from an entry beside it on disk.
func caseOnDisk(root, rel string) error {
	cur := root
	for _, seg := range strings.Split(rel, "/") {
		entries, err := os.ReadDir(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.Name() != seg && strings.EqualFold(e.Name(), seg) {
				have, _ := filepath.Rel(root, filepath.Join(cur, e.Name()))
				return fmt.Errorf("refusing to write %s: %s is there already, and on a case-insensitive file system the two are one", rel, filepath.ToSlash(have))
			}
		}
		cur = filepath.Join(cur, seg)
	}
	return nil
}

// decide says what Write does with f, in the umbrella r at root.
func decide(ctx context.Context, r *os.Root, root string, f File, opt Options) (Action, error) {
	st, err := r.Lstat(filepath.FromSlash(f.Path))
	if errors.Is(err, fs.ErrNotExist) {
		if opt.DryRun {
			return WouldWrite, nil
		}
		return Wrote, nil
	}
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", fmt.Errorf("refusing to write %s: it exists and is not a regular file", f.Path)
	}
	have, err := r.ReadFile(filepath.FromSlash(f.Path))
	if err != nil {
		return "", err
	}
	if bytes.Equal(have, f.Data) || !opt.Replace {
		return Kept, nil
	}
	repo := filepath.Join(root, filepath.FromSlash(f.Repo))
	rel := strings.TrimPrefix(f.Path, f.Repo+"/")
	if f.Repo == "" {
		rel = f.Path
	}
	// Only a file git tracks, with no change staged or not, is replaced: git is the way back. An untracked or ignored
	// file has none, so it is refused too.
	changes, err := git.Run(ctx, repo, "--no-optional-locks", "--literal-pathspecs", "status", "--porcelain",
		"--untracked-files=all", "--ignored=matching", "--", rel)
	if err != nil {
		return "", fmt.Errorf("refusing to replace %s: git cannot say whether it has changes that are not committed: %w", f.Path, err)
	}
	switch {
	case strings.HasPrefix(changes, "??"):
		return "", fmt.Errorf("refusing to replace %s: git does not track it, so nothing could bring it back; commit it or move it aside first", f.Path)
	case strings.HasPrefix(changes, "!!"):
		return "", fmt.Errorf("refusing to replace %s: git ignores it, so nothing could bring it back; commit it or move it aside first", f.Path)
	case changes != "":
		return "", fmt.Errorf("refusing to replace %s: it has changes that are not committed; commit or discard them first", f.Path)
	}
	if opt.DryRun {
		return WouldReplace, nil
	}
	return Replaced, nil
}
