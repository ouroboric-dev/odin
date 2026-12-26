package runcopy

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// Notes is one line for each thing that a run of the project, started at from, leaves out or brings along: uncommitted
// changes, commits of what is checked out that the run does not start from, commits of the start that origin lacks, a start branch behind origin, a leaf pinned behind its default
// branch, and files in Git LFS. It changes nothing in the operator's repositories and fetches nothing. It refuses what
// no copy can be made of.
func Notes(ctx context.Context, project, from string) ([]string, error) {
	s, err := openSource(ctx, project, from, false)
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
	n, err := s.uncommitted(ctx, s, ignore)
	if err != nil {
		return nil, err
	}
	add("the project", n, "files", uncommitted)
	if where, at, n, err := aside(ctx, s.own, s.commit); err != nil {
		return nil, err
	} else if n > 0 {
		from := cmp.Or(where, at)
		if b, _, err := named(ctx, s.own, from); where != "" && (err != nil || b != where) { // a tag has that name too
			from = localRefs + where
		}
		lines = append(lines, away("the project", where, n, "start with "+shell.Line("--from", from)))
	}
	if err := s.remoteNotes(ctx, add); err != nil {
		return nil, err
	}
	if n, err = lfsFiles(ctx, s.own, s.commit); err != nil {
		return nil, err
	}
	add("the project", n, ".gitattributes files", lfs)

	for _, l := range s.leaves {
		if l.inWorkTree() {
			if l.below != nil {
				n, err = s.uncommitted(ctx, l.below, ignore)
			} else {
				n, err = uncommittedFiles(ctx, l.gitDir, filepath.Join(l.in.dir, l.at), ignore, "")
			}
			if err != nil {
				return nil, err
			}
			add(l.path, n, "files", uncommitted)
			if where, at, n, err := aside(ctx, l.gitDir, l.pin); err != nil {
				return nil, err
			} else if n > 0 {
				said, err := onDefault(ctx, l.objects, at)
				if err != nil {
					return nil, err
				}
				// The line on its project tells how to start from what is checked out there, which may pin it already.
				if head, err := resolve(ctx, l.in.own, "HEAD"); err != nil {
					return nil, err
				} else if head != "" {
					pin, err := pinOf(ctx, l.in.own, head, l.at)
					if err != nil {
						return nil, err
					}
					said = said || pin == at
				}
				if !said {
					lines = append(lines, away(l.path, where, n, l.repin()+", and start from that commit"))
				}
			}
		} else if l.strayFiles() {
			lines = append(lines, l.path+": the folder holds files and is not checked out: the run does not have them")
		}
		if l.objects == "" {
			continue
		}
		branch, n, err := behindDefault(ctx, l.objects, l.pin)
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

// repin says how a new commit of l gets into the project: by a pin in each project from l up.
func (l *leaf) repin() string {
	said := "commit the new pin of " + l.at + " in " + l.in.name()
	for up := l.in.entry; up != nil; up = up.in.entry {
		said += " and that of " + up.at + " in " + up.in.name()
	}
	return said
}

// away is the line on n commits of what is checked out in who, on branch or on none, that the run does not have.
func away(who, branch string, n int, help string) string {
	if branch == "" {
		branch = "no branch"
	}
	commits, them := "commits", "them"
	if n == 1 {
		commits, them = "commit", "it"
	}
	return fmt.Sprintf("%s: you are on %s, with %d %s that the run does not have: to have %s, %s", who, branch, n, commits, them, help)
}

// aside is the branch and the commit that are checked out in the repository of gitDir, and how many commits there start lacks. branch
// is "" on none, and a repository with no commit gives 0.
func aside(ctx context.Context, gitDir, start string) (branch, commit string, n int, err error) {
	if commit, err = resolve(ctx, gitDir, "HEAD"); err != nil || commit == "" {
		return "", "", 0, err
	}
	if branch, err = ask(ctx, gitDir, "symbolic-ref", "--quiet", "HEAD"); err != nil {
		return "", "", 0, err
	}
	if ok, err := has(ctx, gitDir, start+"^{commit}"); err != nil || !ok {
		return "", "", 0, err
	}
	n, err = count(ctx, gitDir, commit, "--not", start)
	return strings.TrimPrefix(branch, localRefs), commit, n, err
}

// onDefault reports whether the default branch of the repository of gitDir, the local one or the one last fetched, holds commit: behindDefault counts it then.
func onDefault(ctx context.Context, gitDir, commit string) (bool, error) {
	_, heads, err := defaultHeads(ctx, gitDir)
	if err != nil || len(heads) == 0 {
		return false, err
	}
	n, err := count(ctx, gitDir, append([]string{commit, "--not"}, heads...)...)
	return n == 0, err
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

// behindDefault is the default branch of the repository of gitDir, and how many of its commits, local ones and those of origin as
// last fetched, pin lacks. A repository with no known default branch gives 0.
func behindDefault(ctx context.Context, gitDir, pin string) (branch string, n int, err error) {
	branch, heads, err := defaultHeads(ctx, gitDir)
	if err != nil || len(heads) == 0 {
		return "", 0, err
	}
	n, err = count(ctx, gitDir, append(heads, "--not", pin)...)
	return branch, n, err
}

// defaultHeads is the default branch of the repository of gitDir and its commits, the local one and the one last fetched, none when it is not known.
func defaultHeads(ctx context.Context, gitDir string) (branch string, heads []string, err error) {
	branch, local, err := defaultBranch(ctx, gitDir)
	if err != nil || local == "" {
		return "", nil, err
	}
	heads = []string{local}
	theirs, err := resolve(ctx, gitDir, originRefs+branch)
	if err == nil && theirs != "" {
		heads = append(heads, theirs)
	}
	return branch, heads, err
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

// uncommitted is how many files of the working tree of the project p are not as its HEAD has them, with one for each repository that p
// lists and that is checked out at another commit. git status would ask each leaf's .git file for that, so it is told to leave them out.
func (s *source) uncommitted(ctx context.Context, p *source, ignore string) (int, error) {
	n, err := uncommittedFiles(ctx, p.own, p.dir, ignore, ".factory/")
	if err != nil {
		return 0, err
	}
	head, err := resolve(ctx, p.own, "HEAD")
	if err != nil || head == "" {
		return n, err
	}
	for _, l := range s.leaves {
		if l.in != p || !l.inWorkTree() {
			continue
		}
		pin, err := pinOf(ctx, p.own, head, l.at)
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

// inWorkTree reports whether l is checked out in this working tree of its project, and that one too. Its git folder can be there without
// that: in a linked worktree, or when the operator removed its folder.
func (l *leaf) inWorkTree() bool {
	work, err := under(l.in.dir, l.at)
	if err != nil || l.gitDir == "" || l.in.entry != nil && !l.in.entry.inWorkTree() {
		return false
	}
	_, err = os.Lstat(filepath.Join(work, ".git"))
	return err == nil
}

// strayFiles reports whether the folder of l, which is not checked out, holds anything: its .git file can be gone, or a
// person put files there. No git can say what they are.
func (l *leaf) strayFiles() bool {
	work, err := under(l.in.dir, l.at)
	if err != nil || l.in.entry != nil && !l.in.entry.inWorkTree() {
		return false
	}
	entries, _ := os.ReadDir(work)
	return len(entries) > 0
}

// uncommittedFiles is how many files of the working tree dir are not as the HEAD of gitDir has them. New files in the folder but, such
// as the one of the records of runs in place, are none of them.
func uncommittedFiles(ctx context.Context, gitDir, dir, ignore, but string) (int, error) {
	repo := at(gitDir)
	repo.WorkTree = dir
	off, err := noFilters(ctx, gitDir)
	if err != nil {
		return 0, err
	}
	repo.Env = append(repo.Env, off...)
	out, err := repo.Output(ctx, "--no-optional-locks", "-c", "core.excludesFile="+ignore, "status", "--porcelain=v1", "-z",
		"--no-renames", "--untracked-files=all", "--ignore-submodules=all")
	n := bytes.Count(out, []byte{0})
	if but != "" {
		n -= bytes.Count(append([]byte{0}, out...), []byte("\x00?? "+but))
	}
	return n, err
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
