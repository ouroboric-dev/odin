package runcopy

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ouroboric-dev/odin/internal/git"
)

// Notes is one line for each thing that a run of the project, started at from, leaves out or brings along: uncommitted
// changes, commits of the start that origin lacks, a start branch behind origin, a leaf pinned behind its default
// branch, and files in Git LFS. It changes nothing in the operator's repositories and fetches nothing. It refuses what
// no copy can be made of.
func Notes(ctx context.Context, project, from string) ([]string, error) {
	s, err := openSource(ctx, project, from)
	if err != nil {
		return nil, err
	}
	return s.notes(ctx)
}

func (s *source) notes(ctx context.Context) ([]string, error) {
	var lines []string
	add := func(who string, n int, things, text string) {
		if n == 1 {
			things = strings.TrimSuffix(things, "s")
		}
		if n > 0 {
			lines = append(lines, fmt.Sprintf("%s: %d %s %s", who, n, things, text))
		}
	}
	const uncommitted = "not committed: the run does not have them"
	const lfs = "with the filter lfs: the run has the pointers that git holds, not the contents"

	ignore, err := ignoreFile(ctx)
	if err != nil {
		return nil, err
	}
	n, err := s.uncommitted(ctx, ignore)
	if err != nil {
		return nil, err
	}
	add("the project", n, "files", uncommitted)
	if err := s.remoteNotes(ctx, add); err != nil {
		return nil, err
	}
	if n, err = lfsFiles(ctx, s.own, s.commit); err != nil {
		return nil, err
	}
	add("the project", n, ".gitattributes files", lfs)

	for _, l := range s.leaves {
		if s.inWorkTree(l) {
			if n, err = uncommittedFiles(ctx, l.gitDir, filepath.Join(s.dir, l.path), ignore); err != nil {
				return nil, err
			}
			add(l.path, n, "files", uncommitted)
		} else if s.strayFiles(l) {
			lines = append(lines, l.path+": the folder holds files and is not checked out: the run does not have them")
		}
		if l.objects == "" {
			continue
		}
		branch, n, err := behindDefault(ctx, l)
		if err != nil {
			return nil, err
		}
		add(l.path, n, "commits", "on "+branch+" that the pinned commit lacks: the run does not have them")
		if n, err = lfsFiles(ctx, l.objects, l.pin); err != nil {
			return nil, err
		}
		add(l.path, n, ".gitattributes files", lfs)
	}
	return lines, nil
}

// remoteNotes compares the start with origin, as last fetched.
func (s *source) remoteNotes(ctx context.Context, add func(who string, n int, things, text string)) error {
	if tracked, err := read(ctx, s.own, "for-each-ref", "--count=1", originRefs); err != nil || tracked == "" {
		return err // no origin, or one that was never fetched
	}
	n, err := count(ctx, s.own, s.commit, "--not", "--remotes=origin")
	if err != nil {
		return err
	}
	start := "of the start"
	if s.branch != "" {
		start = "on " + s.branch
	}
	add("the project", n, "commits", start+" that origin lacks: they are in the run")
	if s.branch == "" {
		return nil
	}
	theirs, err := resolve(ctx, s.own, originRefs+s.branch)
	if err != nil || theirs == "" {
		return err
	}
	if n, err = count(ctx, s.own, theirs, "--not", s.commit); err != nil {
		return err
	}
	add("the project", n, "commits", "on origin/"+s.branch+", as last fetched, that "+s.branch+" lacks: the run does not have them")
	return nil
}

// behindDefault is the default branch of l's repository, and how many of its commits, local ones and those of origin as
// last fetched, the pin lacks. A repository with no known default branch gives 0.
func behindDefault(ctx context.Context, l leaf) (branch string, n int, err error) {
	branch, local, err := defaultBranch(ctx, l.objects)
	if err != nil || local == "" {
		return "", 0, err
	}
	heads := []string{local}
	theirs, err := resolve(ctx, l.objects, originRefs+branch)
	if err != nil {
		return "", 0, err
	} else if theirs != "" {
		heads = append(heads, theirs)
	}
	n, err = count(ctx, l.objects, append(heads, "--not", l.pin)...)
	return branch, n, err
}

func count(ctx context.Context, gitDir string, revs ...string) (int, error) {
	out, err := read(ctx, gitDir, append([]string{"rev-list", "--count"}, revs...)...)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(out)
}

// lfsFiles is how many .gitattributes files of commit name the filter lfs.
func lfsFiles(ctx context.Context, gitDir, commit string) (int, error) {
	out, err := ask(ctx, gitDir, "grep", "-l", "-z", "-a", "--no-recurse-submodules", "-E",
		"-e", `^[[:space:]]*[^#[:space:]].*[[:space:]]filter=lfs([[:space:]]|$)`, commit, "--", ":(top,glob)**/.gitattributes")
	return strings.Count(out, "\x00"), err
}

// uncommitted is how many files of the project's working tree are not as its HEAD has them, with one for each leaf that
// is checked out at another commit. git status would ask each leaf's .git file for that, so it is told to leave them out.
func (s *source) uncommitted(ctx context.Context, ignore string) (int, error) {
	n, err := uncommittedFiles(ctx, s.own, s.dir, ignore)
	if err != nil {
		return 0, err
	}
	head, err := resolve(ctx, s.own, "HEAD")
	if err != nil || head == "" {
		return n, err
	}
	for _, l := range s.leaves {
		if !s.inWorkTree(l) {
			continue
		}
		pin, err := pinOf(ctx, s.own, head, l.path)
		if err != nil {
			return 0, err
		}
		if at, err := resolve(ctx, l.gitDir, "HEAD"); err != nil {
			return 0, err
		} else if pin != "" && at != "" && at != pin {
			n++
		}
	}
	return n, nil
}

// inWorkTree reports whether l is checked out in this working tree of the project. Its git folder can be there without
// that: in a linked worktree, or when the operator removed its folder.
func (s *source) inWorkTree(l leaf) bool {
	work, err := under(s.dir, l.path)
	if err != nil || l.gitDir == "" {
		return false
	}
	_, err = os.Lstat(filepath.Join(work, ".git"))
	return err == nil
}

// strayFiles reports whether the folder of l, which is not checked out, holds anything: its .git file can be gone, or a
// person put files there. No git can say what they are.
func (s *source) strayFiles(l leaf) bool {
	work, err := under(s.dir, l.path)
	if err != nil {
		return false
	}
	entries, _ := os.ReadDir(work)
	return len(entries) > 0
}

// uncommittedFiles is how many files of the working tree dir are not as the HEAD of gitDir has them.
func uncommittedFiles(ctx context.Context, gitDir, dir, ignore string) (int, error) {
	repo := at(gitDir)
	repo.WorkTree = dir
	off, err := noFilters(ctx, gitDir)
	if err != nil {
		return 0, err
	}
	repo.Env = append(repo.Env, off...)
	out, err := repo.Output(ctx, "--no-optional-locks", "-c", "core.excludesFile="+ignore, "status", "--porcelain=v1", "-z",
		"--no-renames", "--untracked-files=all", "--ignore-submodules=all")
	return bytes.Count(out, []byte{0}), err
}

// noFilters is the environment that turns off each filter program that the config of gitDir names. git status starts one
// for a file that a .gitattributes gives it, and a session can write that file in a leaf. A name may hold a =, which
// git -c would cut.
func noFilters(ctx context.Context, gitDir string) ([]string, error) {
	out, err := ask(ctx, gitDir, "config", "--null", "--name-only", "--get-regexp", `^filter\..*\.(clean|smudge|process|required)$`)
	if err != nil {
		return nil, err
	}
	var env []string
	n := 0
	for key := range strings.SplitSeq(out, "\x00") {
		if key == "" {
			continue
		}
		value := ""
		if strings.HasSuffix(key, ".required") {
			value = "false"
		}
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", n, key), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", n, value))
		n++
	}
	return append(env, fmt.Sprintf("GIT_CONFIG_COUNT=%d", n)), nil
}

// ignoreFile is the operator's own ignore file: core.excludesFile of their git config, or git's default place. Odin reads
// no other setting of theirs, and git takes the file as a list of patterns.
func ignoreFile(ctx context.Context) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return os.DevNull, nil //nolint:nilerr // no home, so no file of theirs
	}
	xdg := os.Getenv("XDG_CONFIG_HOME")
	if xdg == "" {
		xdg = filepath.Join(home, ".config")
	}
	for _, config := range []string{filepath.Join(home, ".gitconfig"), filepath.Join(xdg, "git", "config")} {
		if _, err := os.Stat(config); err != nil {
			continue
		}
		file, err := git.Run(ctx, home, "config", "--file", config, "--type=path", "--get", "core.excludesFile")
		if err == nil {
			return file, nil
		} else if !saidNo(ctx, err) {
			return "", err
		}
	}
	return filepath.Join(xdg, "git", "ignore"), nil
}
