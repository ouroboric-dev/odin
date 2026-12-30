// Package pointer moves a leaf's pointer in its parent umbrella (spec §3.4). A move means "this
// child, at this commit, passed this level's checks", so it spans one level only: the parent gets
// one commit, and nothing above it moves.
package pointer

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/leaf"
	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/shrink"
	"github.com/ouroboric-dev/odin/internal/tree"
)

// Spec is the move.
type Spec struct {
	Parent     tree.Node                       // the umbrella whose pointer moves
	Child      string                          // the leaf's path in it
	Leaf       *leaf.Leaf                      // the leaf, checked out at To, or at a commit To holds, which the move stands it at
	To         string                          // the commit the pointer moves to
	Lock       string                          // the parent's lock file
	Check      func(ctx context.Context) error // the leaf's checks, at To; nil when they do not run again (land checked To)
	Acceptance func(ctx context.Context) error // the parent's acceptance tests, with the leaf at To
	Generated  []string                        // generated files of the parent, each a literal path, committed with the move
	SkipShrink bool                            // the operator approved shrink-guard for this move
	// Guard, when set, is asked before the checks, with Child, the Generated files, and then each other path that the
	// commit would change, as git names it. An error stops the move with that error as it is, never a *Refused: it is a stop for a person
	// (guardrail-change), not work for a loop. It is asked again after the checks, since the generated files are read then.
	// tree is the tree of the commit: what the guard passes last is what is committed.
	Guard   func(ctx context.Context, changed []string, tree string) error
	Message string // the commit message
}

// Result is the move made.
type Result struct {
	From, To string // the pointer before and after
	Commit   string // the parent's commit; "" when the pointer was already at To
}

// Refused is a move whose checks failed. Nothing was committed.
type Refused struct {
	Why string
	Err error
}

func (r *Refused) Error() string { return fmt.Sprintf("pointer move refused (%s): %v", r.Why, r.Err) }
func (r *Refused) Unwrap() error { return r.Err }

// Move moves the pointer under the parent's lock. A generated file under half its rows is a
// *shrink.Error unless SkipShrink is set; failed checks are a *Refused. Either way nothing moves. When the leaf
// stands at a commit To holds, main has moved forward from it: the move takes To as it is, stands the leaf at To
// so the checks run on that commit, and moves the pointer to it. A leaf that To does not hold is refused.
func Move(ctx context.Context, s Spec) (Result, error) {
	release, err := lock.Take(s.Lock)
	if err != nil {
		return Result{}, err
	}
	defer release()
	p := s.Parent.Dir
	res := Result{To: s.To}
	s.Generated = asGitNames(s.Generated)
	if res.From, err = git.Run(ctx, p, "rev-parse", "HEAD:"+s.Child); err != nil {
		return res, err
	}
	if res.From == s.To {
		return res, nil
	}
	if head, err := s.Leaf.Head(ctx); err != nil {
		return res, err
	} else if head != s.To {
		if _, err := s.Leaf.Git(ctx, "merge-base", "--is-ancestor", head, s.To); err != nil {
			return res, fmt.Errorf("the leaf %s is at %s, not %s, and %s does not hold it: check the leaf out at the commit the pointer moves to, or put main back to the leaf's commit and resume", s.Child, head, s.To, s.To)
		}
		if _, err := s.Leaf.Git(ctx, "switch", "-q", "--detach", s.To); err != nil {
			return res, err
		}
	}
	if err := nothingStaged(ctx, p); err != nil {
		return res, err
	}
	if _, _, err := s.judged(ctx); err != nil {
		return res, err
	}
	if s.Check != nil {
		if err := s.Check(ctx); err != nil {
			return res, &Refused{Why: "checks", Err: err}
		}
	}
	if err := s.Acceptance(ctx); err != nil {
		return res, &Refused{Why: "acceptance", Err: err}
	}
	// The checks and acceptance tests ran leaf code. Re-check the leaf before any parent git touches
	// it, and record the pointer below with update-index, never a git that reads the leaf's .git file
	// (decision 3).
	if err := s.Leaf.Guard(); err != nil {
		return res, err
	}
	// The commit below is built from the umbrella's index, and a person may work there while the checks run.
	if err := nothingStaged(ctx, p); err != nil {
		return res, err
	}
	head, treeSHA, err := s.judged(ctx)
	if err != nil {
		return res, err
	}
	for _, f := range s.Generated {
		if there, err := inEither(ctx, p, head, f); err != nil {
			return res, err
		} else if !there {
			return res, fmt.Errorf("the generated file %s is not in %s: nothing made it", f, p)
		}
	}
	if !s.SkipShrink {
		for _, f := range s.Generated {
			prev, err := inTree(ctx, p, head, f) // a file new in this move has no rows
			if err != nil {
				return res, err
			}
			next, err := inTree(ctx, p, treeSHA, f)
			if err != nil {
				return res, err
			}
			if err := shrink.Guard(f, prev, next); err != nil {
				return res, err
			}
		}
	}
	// Commit the tree that the guard judged, through plumbing only (treeOf). The umbrella's index is at head, by the
	// staged-changes check above, and goes to the tree too. No step starts a git inside the leaf, so the leaf's .git file
	// is never read. s.To is Odin's own fact, not whatever the leaf's HEAD or .git now says.
	if _, err := git.Run(ctx, p, "read-tree", "-i", "-m", head, treeSHA); err != nil {
		return res, err
	}
	commit, err := git.Run(ctx, p, "commit-tree", treeSHA, "-p", head, "-m", s.Message)
	if err != nil {
		return res, err
	}
	// update-ref with the old value moves the umbrella's branch only if it hasn't moved meanwhile.
	if _, err := git.Run(ctx, p, "update-ref", "-m", s.Message, "HEAD", commit, head); err != nil {
		return res, err
	}
	res.Commit = commit
	return res, nil
}

// judged asks the guard about the commit that the move would make now, and returns the umbrella's head and the tree of
// that commit.
func (s Spec) judged(ctx context.Context) (head, treeSHA string, err error) {
	p := s.Parent.Dir
	if head, err = git.Run(ctx, p, "rev-parse", "HEAD"); err != nil {
		return "", "", err
	}
	if treeSHA, err = treeOf(ctx, p, head, s.Child, s.To, s.Generated); err != nil || s.Guard == nil {
		return head, treeSHA, err
	}
	out, err := git.Output(ctx, p, "diff-tree", "-r", "-z", "--name-only", "--no-renames", "--ignore-submodules=none", head, treeSHA)
	if err != nil {
		return "", "", err
	}
	changed := append([]string{s.Child}, s.Generated...)
	for _, f := range strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		if f != "" && !slices.Contains(changed, f) {
			changed = append(changed, f)
		}
	}
	return head, treeSHA, s.Guard(ctx, changed, treeSHA)
}

// treeOf is the tree that a move of child to the commit to makes of base in the umbrella dir, with the generated files as
// they are now. A generated file that is in neither base nor the folder is left out: the checks may still make it. The
// tree is built in an index of its own, so the umbrella's index stays as it is.
func treeOf(ctx context.Context, dir, base, child, to string, generated []string) (string, error) {
	own, err := os.MkdirTemp("", "ygg-move-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(own)
	// update-index writes the gitlink straight into the index.
	steps := [][]string{{"read-tree", base}, {"update-index", "--cacheinfo", "160000," + to + "," + child}}
	for _, f := range generated {
		if st, err := os.Lstat(filepath.Join(dir, f)); err == nil && st.IsDir() {
			return "", fmt.Errorf("the generated file %s is a folder in %s: generated: names files", f, dir)
		}
		if there, err := inEither(ctx, dir, base, f); err != nil {
			return "", err
		} else if there {
			steps = append(steps, []string{"--literal-pathspecs", "add", "--", f})
		}
	}
	var out []byte
	for _, args := range append(steps, []string{"write-tree"}) {
		if out, err = git.OutputEnv(ctx, dir, []string{"GIT_INDEX_FILE=" + filepath.Join(own, "index")}, args...); err != nil {
			return "", err
		}
	}
	return strings.TrimSpace(string(out)), nil
}

func asGitNames(files []string) []string {
	var all []string
	for _, f := range files {
		all = append(all, path.Clean(filepath.ToSlash(f)))
	}
	return all
}

// inTree is the content of f in tree, a commit or a tree of the umbrella dir; nothing when it has no such file.
func inTree(ctx context.Context, dir, tree, f string) ([]byte, error) {
	there, err := git.Run(ctx, dir, "--literal-pathspecs", "ls-tree", "--full-tree", tree, "--", f)
	if err != nil || there == "" {
		return nil, err
	}
	return git.Output(ctx, dir, "show", tree+":"+f)
}

// inEither says whether the umbrella dir holds f, in its folder or in the commit base.
func inEither(ctx context.Context, dir, base, f string) (bool, error) {
	if _, err := os.Lstat(filepath.Join(dir, f)); err == nil {
		return true, nil
	}
	out, err := git.Run(ctx, dir, "--literal-pathspecs", "ls-tree", "--full-tree", base, "--", f)
	return out != "", err
}

// nothingStaged refuses an umbrella whose index holds a change: a move commits the index, and only its own.
func nothingStaged(ctx context.Context, dir string) error {
	staged, err := git.Run(ctx, dir, "diff", "--cached", "--name-only", "--ignore-submodules=none")
	if err != nil || staged == "" {
		return err
	}
	return fmt.Errorf("the umbrella %s has staged changes (%s), and a move of a pointer commits its own alone: commit or unstage them first. "+
		"A move that was stopped may have left them: git reset unstages them and keeps the files", dir, strings.ReplaceAll(staged, "\n", ", "))
}
