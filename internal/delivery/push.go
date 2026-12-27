package delivery

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/ledger"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// This file pushes the branches of a run with the operator's own git settings (change run-copy-and-single-repository, R17 to R19). No
// push runs in the run's copy, and what delivery.json says of a place is compared and never used.

// PushState is what became of one repository of a push.
type PushState int

const (
	Pushing   PushState = iota // it is about to be pushed
	Pushed                     // it arrived
	WasPushed                  // an earlier push brought the same commit
	NotPushed                  // Why says why, and what to do
)

// PushLine is what a person is told of one repository.
type PushLine struct {
	Path   string // from the project, "." for the project itself
	State  PushState
	Commit string
	To     string // the remote and where it leads, with no password or token; "" when it was not worked out
	Why    string
}

// Push is a push of a run's branches that can begin: nothing of it is refused as a whole.
type Push struct {
	place  runcopy.Place
	state  *run.State
	runDir string
	d      *delivery // the entries as delivery.json has them
}

// OpenPush looks at all that refuses a push of the run, whatever its status, before anything is pushed. The caller holds the run's lock.
func OpenPush(ctx context.Context, p runcopy.Place, s *run.State, runDir string) (*Push, error) {
	if !p.InCopy() {
		return nil, fmt.Errorf("run %s worked in place, in %s, so what it started could write to the git folders there: ygg pushes nothing from them. "+
			"Look at its branch %s in each repository there, and push it yourself", s.ID, shell.Shown(p.Dir), run.Branch(s.ID))
	}
	if p.Copy.Run != s.ID || filepath.Base(p.Dir) != p.Copy.Name || runDir != run.Dir(p.Dir, s.ID) {
		return nil, fmt.Errorf("%s is not the folder of run %s in its copy", runDir, s.ID)
	}
	f, err := read(runDir, s.ID)
	if err != nil {
		return nil, err
	}
	if f == nil {
		if s.Status == run.StatusDone {
			return nil, fmt.Errorf("the work of run %s is not in your repositories yet, so there is nothing to push. This puts it there: %s", s.ID, run.Command("", "run resume", s.ID))
		}
		return nil, fmt.Errorf("run %s is not done, and none of its work is in your repositories yet, so there is nothing to push. This says where it stands: %s",
			s.ID, run.Command("", "view status", s.ID))
	}
	u := &Push{place: p, state: s, runDir: runDir, d: &delivery{id: s.ID, copy: p.Copy, own: filepath.Join(p.Dir, ".git"), branch: "refs/heads/" + run.Branch(s.ID)}}
	for _, r := range f.Repositories {
		u.d.entries = append(u.d.entries, &entry{DeliveredRepo: r})
	}
	if err := u.compare(ctx); err != nil {
		return nil, err
	}
	return u, u.sandboxed(ctx)
}

// compare refuses a delivery.json that names another git folder than the one that Odin works out for the repository.
func (u *Push) compare(ctx context.Context) error {
	var names map[string]string // of the submodules in the run's tree, read when the run created a repository
	for _, e := range u.d.entries {
		if e.State == statePending {
			continue // nothing of it is pushed
		}
		want, err := "", error(nil)
		l, isLeaf := u.place.Copy.Leaves[e.Path]
		switch {
		case e.Path == projectPath:
			want = u.place.Copy.GitDir
		case isLeaf && e.State == stateKept && l.GitDir == "":
			want, err = u.place.Copy.GitDirIn(u.place.Dir, e.Path)
		case isLeaf && e.State == stateDelivered:
			want = l.GitDir
		case !isLeaf && e.Created && e.State == stateDelivered:
			if names == nil {
				if names, err = runcopy.SubmoduleNames(ctx, u.d.own, mainRef); err != nil {
					return err
				}
			}
			want, err = runcopy.GitDirOf(u.place.Copy.GitDir, names[e.Path])
		}
		if err != nil {
			return fmt.Errorf("the repository %q: %w", e.Path, err)
		}
		if want == "" || e.GitDir != want {
			return fmt.Errorf("%s names %s as the git folder of %q, and that is not the one that ygg knows for it: nothing is pushed",
				filepath.Join(u.runDir, schema.DeliveryFile), e.GitDir, e.Path)
		}
	}
	return nil
}

// sandboxed refuses the push when this run, or one in place that the project, or a project that it lists, still has the records of, had a session
// with no sandbox: such a run could write any folder of the operator, what ygg reads here too.
func (u *Push) sandboxed(ctx context.Context) error {
	why := ""
	if open, err := hadNoSandbox(u.runDir, true); err != nil {
		why = fmt.Sprintf("ygg cannot tell whether run %s had a sandbox (%s)", u.state.ID, shell.Shown(err.Error()))
	} else if open {
		why = fmt.Sprintf("run %s had a session with no sandbox", u.state.ID)
	}
	if why == "" {
		var list []runcopy.Run
		for _, project := range u.projects() {
			in, _, err := runcopy.RunsOf("", project)
			if err != nil {
				return fmt.Errorf("ygg cannot tell which runs worked in place in %s: %w", shell.Shown(project), err)
			}
			list = append(list, in...)
		}
		for _, r := range list {
			if open, err := hadNoSandbox(r.Records(), false); err != nil {
				why = fmt.Sprintf("ygg cannot tell whether run %s, which worked in place in %s, had a sandbox (%s)", r.ID, shell.Shown(r.Dir), shell.Shown(err.Error()))
			} else if open {
				why = fmt.Sprintf("run %s, which worked in place in %s, had a session with no sandbox", r.ID, shell.Shown(r.Dir))
			}
			if why != "" {
				break
			}
		}
	}
	if why == "" {
		return nil
	}
	lines := []string{why + ", so what it started could write to any folder of yours, the git folders and their settings too: ygg pushes nothing. Look at them first, and then push yourself:"}
	for _, e := range u.d.entries {
		line := fmt.Sprintf("%q is not in your repositories", e.Path)
		switch e.State {
		case stateDelivered:
			remote, _, err := remoteOf(ctx, e.GitDir)
			if err != nil {
				return err
			}
			line = u.byHand(e, cmp.Or(remote, "<address>"))
		case stateKept:
			line = fmt.Sprintf("%q is not checked out in the project: the commit %s is in %s", e.Path, e.Landed, e.GitDir)
		}
		lines = append(lines, "  "+line)
	}
	return errors.New(strings.Join(lines, "\n"))
}

// projects is the folders of the operator's project and of each one that it lists, at any depth.
func (u *Push) projects() []string {
	all := []string{u.place.Project}
	for _, path := range slices.Sorted(maps.Keys(u.place.Copy.Leaves)) {
		if u.place.Copy.Leaves[path].Kind == schema.ChildUmbrella {
			all = append(all, filepath.Join(u.place.Project, path))
		}
	}
	return all
}

// hadNoSandbox reports whether the run with the records in dir had a session with no sandbox. The config decides that there is one, and a
// command that goes on with the run may bring another, so each stretch of the ledger is judged for itself: one ends where the run goes on or
// its config changes. A command stops its sandboxes when it ends, so each stretch with a session has a sandbox_up of its own. A session is
// logged before its sandbox starts: when that failed, the ledger says so, and the session did not run. A run whose ledger is gone is
// an error, but for a folder that holds no run at all, when it may be one.
func hadNoSandbox(dir string, must bool) (bool, error) {
	file := filepath.Join(dir, "ledger.jsonl")
	session, sandbox := false, false // of the stretch
	open, err := ledger.Has(file, func(e gungnir.Event) bool {
		switch {
		case e.Name == gungnir.EventRunStarted || e.Name == gungnir.EventRunResumed || e.Name == gungnir.EventConfigChanged:
			if session && !sandbox {
				return true
			}
			session, sandbox = false, false
		case e.Name == gungnir.EventSandboxUp,
			e.Name == gungnir.EventRunFailed && strings.HasPrefix(e.Result, "node "+e.Node+": "+run.SandboxNotStarted),
			e.Name == gungnir.EventGatePending && strings.HasPrefix(e.Note, string(gungnir.GatePolicyViolation)+": "+run.SandboxNotStarted):
			sandbox = true
		case e.Adapter != "":
			session = true
		}
		return false
	})
	if errors.Is(err, fs.ErrNotExist) && !must {
		if _, none := os.Lstat(filepath.Join(dir, "run.json")); errors.Is(none, fs.ErrNotExist) {
			return false, nil
		}
	}
	return open || session && !sandbox, err
}

// byHand is the command with which a person pushes the run's branch from the repository of e.
func (u *Push) byHand(e *entry, remote string) string {
	return shell.Line("git", "--git-dir="+e.GitDir, "push", remote, run.Branch(u.state.ID))
}

// again is the command of this push.
func (u *Push) again() string { return run.Command("", "run push", u.state.ID) }

// Do pushes each branch that is not pushed yet, in the order of delivery.json: created repositories, leaves, the project. tell gets a line
// before each push and one for what became of each repository, and said each line that git and the remote print, with no password
// or token of an address and as it is otherwise. all is false when something was not pushed. An error stops the push: ctx ended,
// or what was pushed could not be written down.
func (u *Push) Do(ctx context.Context, tell func(PushLine), said func(path, line string)) (all bool, err error) {
	all = true
	for _, e := range u.d.entries {
		line := PushLine{Path: e.Path, Commit: e.Landed}
		if e.Pushed == e.Landed && e.State != statePending {
			line.State = WasPushed
			tell(line)
			continue
		}
		line, err := u.one(ctx, e, line, tell, said)
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if err != nil {
			line.State, line.Why = NotPushed, text(err)
		}
		if line.State == Pushed {
			step("pushed " + e.Path)
			e.Pushed, e.PushedAt = e.Landed, time.Now().UTC().Format(time.RFC3339)
			if err := u.d.write(u.runDir); err != nil {
				return false, fmt.Errorf("%q was pushed, and that could not be written down: %w. Run %s again once that is put right: it changes nothing there that has arrived", e.Path, err, u.again())
			}
		}
		all = all && line.State != NotPushed
		tell(line)
	}
	return all, nil
}

// one is the push of e. Its error says why e was not pushed.
func (u *Push) one(ctx context.Context, e *entry, line PushLine, tell func(PushLine), said func(path, line string)) (PushLine, error) {
	if e.State == statePending {
		do := run.Command("", "run resume", u.state.ID)
		if u.state.Status != run.StatusDone {
			do = run.Command("", "view status", u.state.ID) + " (it says how the run goes on)"
		}
		return line, fmt.Errorf("it is not in your repository yet: %s. First run: %s", cmp.Or(e.Reason, "the delivery was stopped"), do)
	}
	if e.Created {
		return line, fmt.Errorf("the run created it, and ygg pushes no such repository yet. Make an empty one at the host and push both branches with its address: %s and then %s",
			shell.Line("git", "--git-dir="+e.GitDir, "push", "<address>", "main"), u.byHand(e, "<address>"))
	}
	p := git.OperatorPush{GitDir: e.GitDir, Dir: e.GitDir, Commit: e.Landed, Branch: run.Branch(u.state.ID)}
	if e.State == stateKept {
		var err error
		if p.Remote, err = u.place.Copy.LeafAddress(ctx, e.Path); err != nil {
			return line, fmt.Errorf("%w. Check the leaf out in the project, fetch the commit from %s, and push it from there", err, e.GitDir)
		}
		line.To = p.Remote
		if err := u.inCopy(ctx, e); err != nil {
			return line, err
		}
		folder, err := runcopy.PushFolder(u.place)
		if err != nil {
			return line, err
		}
		defer os.RemoveAll(folder)
		if _, err := git.Run(ctx, folder, "init", "-q", "--bare", "--template=", "--", folder); err != nil {
			return line, err
		}
		if err := bring(ctx, &entry{DeliveredRepo: e.DeliveredRepo, source: e.GitDir}, folder); err != nil {
			return line, err
		}
		if from, err := ask(ctx, folder, "merge-base", u.startOf(e.Path), e.Landed); err != nil {
			return line, err
		} else if from != u.startOf(e.Path) {
			return line, fmt.Errorf("the commit %s does not come from %s, where the run started, so ygg cannot tell that it is the run's work: look at it in %s", e.Landed, u.startOf(e.Path), e.GitDir)
		}
		step("made the folder of " + e.Path)
		p.GitDir, p.Dir = folder, folder
	} else {
		if err := u.stands(ctx, e); err != nil {
			return line, err
		}
		if e.Path == projectPath {
			if err := u.waits(ctx, e); err != nil {
				return line, err
			}
		}
		var err error
		if p.Remote, line.To, err = remoteOf(ctx, e.GitDir); err != nil {
			return line, err
		} else if p.Remote == "" {
			return line, fmt.Errorf("its repository has no remote named origin, and not one other alone. Name one, then run this again: %s",
				shell.Line("git", "--git-dir="+e.GitDir, "remote", "add", "origin", "<address>"))
		}
		// A remote can have a path from the top of the working tree.
		if tree := filepath.Join(u.place.Project, e.Path); isFolder(tree) {
			p.Dir = tree
		}
	}
	line.State = Pushing
	tell(line)
	out := &remoteText{line: func(s string) { said(e.Path, s) }}
	err := git.PushAsOperator(ctx, p, out)
	out.end()
	if err != nil {
		if out.refusal != "" {
			err = fmt.Errorf("the remote did not take it: %s", out.refusal)
		}
		return line, fmt.Errorf("%w. If the remote has another commit on the branch %s, somebody put it there: look at it, and remove or rename that branch. "+
			"If it did not let you in, see that git can push there from your own terminal. Then run: %s", err, p.Branch, u.again())
	}
	line.State = Pushed
	return line, nil
}

// startOf is the commit that the run's work in the leaf at path begins at: that of its part, in a run of several.
func (u *Push) startOf(path string) string {
	for _, p := range u.state.Parts {
		if p.Repository == path && p.Start != "" {
			return p.Start
		}
	}
	return u.place.Copy.Leaves[path].Start
}

// inCopy is an error unless the commit of e, a leaf that is not checked out, is work that landed in the run's copy, in a repository there
// that has all its objects itself: one that borrows them could bring the commits of another repository of the operator.
func (u *Push) inCopy(ctx context.Context, e *entry) error {
	for _, name := range []string{"objects/info/alternates", "commondir"} {
		if _, err := os.Lstat(filepath.Join(e.GitDir, name)); err == nil {
			return fmt.Errorf("its repository in the run's copy, %s, has a file %s, which leads git to another repository, and ygg made none: nothing of it is pushed. Look at it first", e.GitDir, name)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if err := filepath.WalkDir(filepath.Join(e.GitDir, "objects"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.Type()&fs.ModeSymlink != 0 {
			err = fmt.Errorf("its repository in the run's copy has a symbolic link at %s, which can lead git to another repository, and ygg made none: nothing of it is pushed. Look at it first", path)
		}
		return err
	}); err != nil {
		return err
	}
	if u.state.Leaves[e.Path].Landed == e.Landed {
		return nil
	}
	if on, err := ask(ctx, e.GitDir, "merge-base", e.Landed, mainRef); err != nil || on == e.Landed {
		return err
	}
	return fmt.Errorf("the commit %s is not on the main of the run's copy, and the run did not record that it landed: look at it in %s", e.Landed, e.GitDir)
}

func isFolder(dir string) bool {
	info, err := os.Stat(dir)
	return err == nil && info.IsDir()
}

// stands is an error unless the run's branch in the operator's repository is where the delivery put it: a person's own commits are
// theirs to push.
func (u *Push) stands(ctx context.Context, e *entry) error {
	if ok, err := runcopy.IsGitDir(e.GitDir); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("its repository %s is not there any more. If it was moved, put it back there", e.GitDir)
	}
	at, err := resolve(ctx, e.GitDir, u.d.branch)
	switch {
	case err != nil:
		return err
	case at == e.Landed:
		return nil
	case at != "":
		return fmt.Errorf("the branch %s in your repository was moved since ygg put it there: it is at %.12s and the run's work at %.12s. ygg pushes no commit but the run's: look at the branch, and push it yourself: %s",
			e.Branch, at, e.Landed, u.byHand(e, "<remote>"))
	}
	return fmt.Errorf("the branch %s is not in your repository any more. If its work is merged, there is nothing to push. Else make it again, and run this again: %s",
		e.Branch, shell.Line("git", "--git-dir="+e.GitDir, "branch", e.Branch, e.Landed))
}

// waits is an error when the project's branch points at a repository that the run created: nobody else could get it. The branch itself
// tells, and not delivery.json.
func (u *Push) waits(ctx context.Context, e *entry) error {
	start, err := pins(ctx, e.GitDir, u.place.Copy.Start)
	if err != nil {
		return err
	}
	now, err := pins(ctx, e.GitDir, e.Landed)
	if err != nil {
		return err
	}
	maps.DeleteFunc(now, func(path, _ string) bool { return start[path] != "" })
	if len(now) == 0 {
		return nil
	}
	return fmt.Errorf("its branch points at what the run created, %s, and nobody else can get that yet. Push that first, give it its address in %s on the branch %s, commit that, and push the branch yourself: %s",
		strings.Join(slices.Sorted(maps.Keys(now)), " and "), modulesFile, e.Branch, u.byHand(e, "<remote>"))
}

// remoteOf is the remote of the operator's repository of gitDir that the run's branch goes to, origin or the only one, and how a
// message names it. It is "" when there is none.
func remoteOf(ctx context.Context, gitDir string) (name, shown string, err error) {
	out, err := repo(gitDir).Run(ctx, "remote")
	if err != nil {
		return "", "", err
	}
	switch all := strings.Split(out, "\n"); {
	case slices.Contains(all, "origin"):
		name = "origin"
	case len(all) == 1 && all[0] != "":
		name = all[0]
	default:
		return "", "", nil
	}
	urls, err := ask(ctx, gitDir, "config", "--get-all", "remote."+name+".pushurl")
	if err == nil && urls == "" {
		urls, err = ask(ctx, gitDir, "config", "--get-all", "remote."+name+".url")
	}
	if err != nil {
		return "", "", err
	}
	var to []string
	for _, url := range strings.Split(urls, "\n") {
		if a := runcopy.Address(url); a != "" {
			to = append(to, a)
		}
	}
	if len(to) == 0 {
		return name, name, nil
	}
	return name, name + " (" + strings.Join(to, " and ") + ")", nil
}

// remoteText takes what git and a remote print, and gives it on line by line. A remote decides how much that is.
type remoteText struct {
	line    func(string)
	rest    []byte
	lines   int
	refusal string // the first line with which git says that a branch was refused
}

const (
	maxRemoteLines = 200
	maxRemoteLine  = 2000 // bytes
)

func (r *remoteText) Write(p []byte) (int, error) {
	r.rest = append(r.rest, p...)
	for {
		i := bytes.IndexAny(r.rest, "\r\n")
		if i < 0 && len(r.rest) < maxRemoteLine {
			return len(p), nil
		}
		if i < 0 || i > maxRemoteLine {
			i = maxRemoteLine
			r.give(string(r.rest[:i]))
			r.rest = r.rest[i:]
			continue
		}
		r.give(string(r.rest[:i]))
		r.rest = r.rest[i+1:]
	}
}

// secret matches the user part of an address that does not go over ssh.
var secret = regexp.MustCompile(`(?i)\b(https?|ftps?)://[^/\s'"]*@`)

func (r *remoteText) give(line string) {
	line = strings.TrimSpace(secret.ReplaceAllString(line, "$1://"))
	if line == "" {
		return
	}
	if rest, ok := strings.CutPrefix(line, "! "); ok && r.refusal == "" {
		r.refusal = strings.Join(strings.Fields(rest), " ")
	}
	r.lines++
	switch {
	case r.lines <= maxRemoteLines:
		r.line(line)
	case r.lines == maxRemoteLines+1:
		r.line("(it said more, which is left out)")
	}
}

func (r *remoteText) end() {
	r.give(string(r.rest))
	r.rest = nil
}

// Paths is the repositories of the push, in its order.
func (u *Push) Paths() []string {
	var all []string
	for _, e := range u.d.entries {
		all = append(all, e.Path)
	}
	return all
}

// Behind reports whether a run that is done landed more after its last delivery, which no entry says. A pending one says so itself.
func (u *Push) Behind() bool {
	if slices.ContainsFunc(u.d.entries, func(e *entry) bool { return e.State == statePending }) {
		return false
	}
	open, _ := Undelivered(u.place, u.state, u.runDir)
	return open
}
