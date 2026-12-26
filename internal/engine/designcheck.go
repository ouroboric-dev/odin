package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"github.com/ouroboric-dev/gleipnir/checks"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// DesignEnv names to a command in a leaf's sandbox the sha256 of the run's design input or, without one, of the leaf's
// own design/ at the commit that its branch starts from, as the run records it (run.State.DesignHash, spec §4.1): the
// design-copy check of a UI leaf compares its design/ with it (spec §9.5). It comes from run.json, never from the leaf as
// a session left it, so nothing that a session does there can change what the check compares with.
const DesignEnv = "YGG_DESIGN_SHA256"

// designRunner is a sandbox's runner that gives every command the design hash.
type designRunner struct {
	runner gungnir.Runner
	sha256 string
}

func (d designRunner) Run(ctx context.Context, c gungnir.Cmd) (gungnir.ExecResult, error) {
	env := maps.Clone(c.Env)
	if env == nil {
		env = map[string]string{}
	}
	env[DesignEnv] = d.sha256
	c.Env = env
	return d.runner.Run(ctx, c)
}

// commitDesign says why commit, of n's leaf, fails the rule that the commit holds the same design, for the session that
// mends it, or "" when it keeps it (run.DesignProblem). Odin asks it on the host before each check of a loop's attempt and
// again at the landing.
func commitDesign(ctx context.Context, r *run.Run, rl *realm.Realm, n schema.Node, commit string) (string, error) {
	why, err := r.DesignProblem(ctx, rl, n.Repo, commit)
	if err != nil || why == "" {
		return "", err
	}
	return fmt.Sprintf("the commit does not hold the same design: %s. No task changes design/: put each file of it back as the task found it, and delete what was added.", why), nil
}

// designMoved is a person's change to design/ on main during the run. The node stops for a person: the task does not go
// back, since its session would put the old design back over the person's.
type designMoved struct{ msg string }

func (d *designMoved) Error() string { return d.msg }

// personsDesign is a *designMoved when design/ changed on main, the commit of main of n's leaf, since the run last left it
// (run.DesignMoved). not says what the node did not do.
func personsDesign(ctx context.Context, r *run.Run, n schema.Node, main, not string) error {
	rl, err := r.Setup.NodeRealm(n)
	if err != nil {
		return &nodeFailure{err}
	}
	commit, err := r.DesignMoved(ctx, rl, n.Repo, main)
	if err != nil || commit == "" {
		return err
	}
	keep := "This run checks the website against the design that it started with. To keep the person's design, start a new run, which takes it."
	if r.State.DesignSHA256 != "" {
		keep = "This run checks the website against its design input. To keep the person's design, start a new run with that design as --design, or without --design where the graph allows it."
	}
	back := "take the change back on main and resume it."
	if n.Kind == schema.KindPointer {
		// The move takes main as it is, and the leaf stands at the landed commit: a revert on main is one commit too many.
		back = "keep that commit on a branch of its own, put main of the website back to the landed commit, and resume it: " + shell.Line("git", "branch", "-f", "main", r.State.Leaves[n.Repo].LeftMain())
	}
	return &designMoved{fmt.Sprintf("a person changed design/ on main of %s during the run (commit %.12s): %s, and main keeps that design. %s To go on with this run, %s",
		n.Repo, commit, not, keep, back)}
}

// landsDesign is commitDesign for the landing of merge node n: a *checkFailed, with its log and its line in the ledger,
// when commit does not hold the same design.
func landsDesign(ctx context.Context, r *run.Run, n schema.Node, attempt int, commit string) error {
	rl, err := r.Setup.NodeRealm(n)
	if err != nil {
		return &nodeFailure{err}
	}
	why, err := commitDesign(ctx, r, rl, n, commit)
	if err != nil || why == "" {
		return err
	}
	log := filepath.Join(r.Dir, "logs", fmt.Sprintf("%s-%d-%s.log", n.ID, attempt, designCopy))
	if err := writeLog(log, why); err != nil {
		return err
	}
	if err := r.Log(gungnir.Event{Name: gungnir.EventCheckResult, Node: n.ID, Attempt: attempt, Result: designCopy + ": " + firstLine(why)}); err != nil {
		return err
	}
	return &checkFailed{name: designCopy, err: errors.New("the commit does not hold the same design"), log: log}
}

// designResult is the result of a check that did not run, since the commit does not hold the same design: one failure
// that says so. log is where it is written.
func designResult(name, log, why string) (checks.Result, error) {
	if err := writeLog(log, why); err != nil {
		return checks.Result{}, err
	}
	return checks.Result{Name: name, ExitCode: 1, Tail: why, Log: log, TypedRun: true,
		Typed: &schema.CheckResult{Check: name, ExitCode: 1, Failures: []schema.CheckFailure{{Kind: designCopy, Message: why}}}}, nil
}

func writeLog(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(text+"\n"), 0o644) //nolint:gosec // as readable as the other logs of the run
}

// envRunner gives every command it runs variables of its own, besides the command's.
type envRunner struct {
	runner gungnir.Runner
	env    map[string]string
}

func (e envRunner) Run(ctx context.Context, c gungnir.Cmd) (gungnir.ExecResult, error) {
	env := maps.Clone(c.Env)
	if env == nil {
		env = map[string]string{}
	}
	maps.Copy(env, e.env)
	c.Env = env
	return e.runner.Run(ctx, c)
}
