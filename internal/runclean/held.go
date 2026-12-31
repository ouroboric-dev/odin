package runclean

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runindex"
	"github.com/ouroboric-dev/odin/internal/tree"
)

// gitWait bounds each git call of the probe.
const gitWait = 10 * time.Second

// prsMax is the most bytes of prs.txt the probe reads: one line a pull request.
const prsMax = 1 << 20

// commitPattern is a full commit id, SHA-1 or SHA-256: what run.json records, and nothing git could read as an option.
var commitPattern = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// probe is the real Probe. locked stands for lock.HeldOrUnknown when it is not nil (tests).
type probe struct {
	locked func(path string) (held, known bool)
}

// NewProbe is the Probe of the real world: the run's lock and run.json, the tree's git dirs, prs.txt and git.
func NewProbe() Probe { return probe{} }

// Running reads the run's lock without taking it (run.Locked); when the lock cannot be read, run.json's status
// decides, and a run.json that cannot be read counts as running.
func (p probe) Running(runDir string) (bool, bool) {
	locked := p.locked
	if locked == nil {
		locked = lock.HeldOrUnknown
	}
	held, known := locked(filepath.Join(runDir, "lock"))
	if known {
		return held, true
	}
	s, err := run.LoadStateToRead(runDir)
	if err != nil {
		return true, false
	}
	return s.Status == run.StatusRunning, false
}

// Busy reads the project's runs lock, which an advancing run holds, without taking it.
func (p probe) Busy(project string) (bool, bool) {
	locked := p.locked
	if locked == nil {
		locked = lock.HeldOrUnknown
	}
	return locked(run.RunsLock(project))
}

// Landed is each leaf of run.json whose landed commit is not its base, sorted by leaf, with the leaf's git dir and
// working copy as the project's tree gives them (never the leaf's own .git file); those are "" when the tree cannot
// be read, and Held then has only prs.txt to go by.
func (p probe) Landed(runDir string) ([]Landed, error) {
	s, err := run.LoadStateToRead(runDir)
	if err != nil {
		return nil, err
	}
	var out []Landed
	for leaf, rec := range s.Leaves {
		if rec.Landed == "" || rec.Landed == rec.Base {
			continue
		}
		out = append(out, Landed{Leaf: leaf, Commit: rec.Landed})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Leaf < out[b].Leaf })
	if len(out) == 0 {
		return nil, nil
	}
	nodes, _ := leafNodes(runindex.ProjectOf(runDir))
	for i := range out {
		if n, ok := nodes[filepath.Clean(out[i].Leaf)]; ok {
			out[i].GitDir, out[i].Dir = n.GitDir, n.Dir
		}
	}
	return out, nil
}

// leafNodes is the checked-out leaves of the tree that holds project, by their path from the project. When the
// tree, or a part of it, cannot be read, it is the leaves that were seen, and the error. It reads the project's own root, never the root a run.json names.
func leafNodes(project string) (map[string]tree.Node, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitWait)
	defer cancel()
	out := map[string]tree.Node{}
	root, rel, err := tree.FindRoot(ctx, project)
	if err != nil {
		return out, err
	}
	err = tree.Walk(ctx, root, func(n tree.Node) error {
		if !n.Present || n.Umbrella != nil {
			return nil
		}
		if p, err := filepath.Rel(rel, n.Path); err == nil && filepath.IsLocal(p) {
			out[p] = n
		}
		return nil
	})
	return out, err
}

// Held reports whether a line of workFolder/prs.txt names the leaf and the commit, as ygg-run-prs.sh writes it
// (<path> <repo> <url> <branch> <landed>), when workFolder is not "", or else whether the commit is an ancestor of the leaf's origin/main, as
// the leaf's git dir has it now (the probe fetches nothing). A commit that a squash merge rewrote is held only by
// prs.txt.
func (p probe) Held(workFolder string, l Landed) (bool, error) {
	if !commitPattern.MatchString(l.Commit) {
		return false, fmt.Errorf("%q is not a commit id", l.Commit)
	}
	if workFolder != "" {
		named, err := namedInPrs(filepath.Join(workFolder, "prs.txt"), l)
		if err != nil || named {
			return named, err
		}
	}
	if l.GitDir == "" {
		return false, fmt.Errorf("the leaf %s is not checked out in the project's tree, so its origin/main cannot be read", l.Leaf)
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitWait)
	defer cancel()
	repo := git.Repo{GitDir: l.GitDir, WorkTree: l.Dir}
	if _, err := repo.Run(ctx, "cat-file", "-e", l.Commit+"^{commit}"); err != nil {
		return false, fmt.Errorf("the leaf %s does not have the commit %s", l.Leaf, l.Commit)
	}
	_, err := repo.Run(ctx, "merge-base", "--is-ancestor", l.Commit, "refs/remotes/origin/main")
	var exit *exec.ExitError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return false, nil
	}
	return false, fmt.Errorf("the leaf %s: %w", l.Leaf, err)
}

// givenUp is why the clone project holds work that tasks of the run gave up, or "": the refs that keep it (taskRef in
// internal/engine) go with the clone. Work that is on a leaf's origin/main is not counted.
func givenUp(project, id string) string {
	var refs []string
	nodes, err := leafNodes(project)
	if err != nil {
		return fmt.Sprintf("cannot tell whether the clone keeps work that run %s gave up: %v; --discard-unpushed lets it go", id, err)
	}
	for _, leaf := range slices.Sorted(maps.Keys(nodes)) {
		ctx, cancel := context.WithTimeout(context.Background(), gitWait)
		repo := git.Repo{GitDir: nodes[leaf].GitDir, WorkTree: nodes[leaf].Dir}
		args := []string{"for-each-ref", "--format=%(refname)"}
		if _, err := repo.Run(ctx, "rev-parse", "-q", "--verify", "refs/remotes/origin/main"); err == nil {
			args = append(args, "--no-merged=refs/remotes/origin/main")
		}
		out, err := repo.Run(ctx, append(args, "refs/ygg/"+id+"/blocked", "refs/ygg/"+id+"/disputed")...)
		cancel()
		if err != nil {
			return fmt.Sprintf("cannot tell whether %s keeps work that run %s gave up: %v; --discard-unpushed lets it go", leaf, id, err)
		}
		for _, ref := range strings.Fields(out) {
			refs = append(refs, ref+" in "+leaf)
		}
	}
	if len(refs) == 0 {
		return ""
	}
	return fmt.Sprintf("the clone alone keeps the work of tasks that run %s gave up: %s. Fetch or push what you want to keep, or pass --discard-unpushed",
		id, strings.Join(refs, ", "))
}

// Engine reads the config_path of the run's run.json, as the dashboard reads it, and the sandbox engine of that
// config as it loads now; a changed config inside a project is refused unless it is committed (run.EngineConfig). A
// named file with the recorded bytes stands for it.
func (p probe) Engine(runDir, named string) (string, string, error) {
	s, err := run.LoadStateToRead(runDir)
	if err != nil {
		return "", "", fmt.Errorf("its run.json cannot be read: %w", err)
	}
	if s.ConfigPath == "" {
		return "", "", errors.New("its run.json records no config")
	}
	config := filepath.Clean(s.ConfigPath)
	from := config
	var done func()
	if data, rerr := os.ReadFile(named); rerr == nil && fmt.Sprintf("%x", sha256.Sum256(data)) == s.ConfigSHA256 { //nolint:gosec // the operator names this file
		from, done = named, credentials.Expect(named, data)
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), gitWait)
		defer cancel()
		if done, err = run.EngineConfig(ctx, s); err != nil {
			return config, "", err
		}
	}
	defer done()
	f, _, err := credentials.LoadOld(from, adapters.All)
	switch {
	case err != nil:
		return config, "", err
	case f.Sandbox == nil:
		return config, "", errors.New("it has no sandbox section")
	}
	return config, f.Sandbox.Engine, nil
}

// namedInPrs reports whether the file prs, when it is there, has a line of l's leaf and commit. A prs.txt that is not
// a regular file is an error.
func namedInPrs(prs string, l Landed) (bool, error) {
	st, err := os.Lstat(prs)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !st.Mode().IsRegular() {
		return false, fmt.Errorf("%s is not a regular file", prs)
	}
	f, err := os.Open(filepath.Clean(prs))
	if err != nil {
		return false, err
	}
	defer f.Close()
	sc := bufio.NewScanner(io.LimitReader(f, prsMax))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 5 && fields[0] == l.Leaf && fields[4] == l.Commit {
			return true, nil
		}
	}
	return false, sc.Err()
}
