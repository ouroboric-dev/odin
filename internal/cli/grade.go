package cli

import (
	"errors"
	"flag"
	"fmt"

	"github.com/ouroboric-dev/odin/internal/engine"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/task"
)

// grade runs ygg run grade: it grades the project of a finished run against the hidden suite of a task and
// writes score.json to the run's folder (spec §11). A run whose graph has a grade node is graded at its
// end; this command grades a run that has none, or whose grade was skipped for want of a grader section (ruling
// R63), or grades again after a refusal was fixed. It needs the grader section all the same. It prints the
// score to the operator, and to nobody else. A refusal exits 2 and builds nothing.
func (c *command) grade(args []string) int {
	f, pos, ok := c.parse("run grade", args, 1, func(fs *flag.FlagSet, f *flags) {
		continuedConfigFlag(fs, f)
		fs.StringVar(&f.task, "task", "", "the task to grade against: a folder of grader.tasks_dir; the default is the task whose instruction.md was the run's brief")
	})
	if !ok {
		return ExitRefused
	}
	if err := c.findRun(f, pos[0]); err != nil {
		return c.refuse(err)
	}
	done, err := c.continued(f, pos[0])
	if err != nil {
		return c.refuse(err)
	}
	defer done()
	c.sendPending(f.project, pos[0])
	r, code := c.open(f, pos[0])
	if r == nil {
		return code
	}
	defer r.Close()
	switch {
	case r.State.Status != run.StatusDone:
		return c.refuse(fmt.Errorf("run %s is %s; grade a run that is done, because its sandboxes and its work are final only then", r.State.ID, r.State.Status))
	case r.Setup.Config.Grader == nil || r.Grader == nil:
		return c.refuse(fmt.Errorf("%s needs the grader and the sandbox sections to grade a run", r.Setup.ConfigPath))
	}
	g, err := engine.Grade(c.ctx, r, f.task)
	c.tellWarnings(r)
	var refusal *task.Refusal
	switch {
	case errors.As(err, &refusal):
		return c.refuse(err)
	case err != nil:
		shell.Tell(c.err, "ygg: run %s: %v\n", r.State.ID, err)
		return ExitFailed
	}
	if g.Note != "" {
		shell.Tell(c.err, "ygg: %s\n", g.Note)
	}
	s := g.Score
	shell.Tell(c.out, "Graded run %s: %s %s against suite %s.\nreward:        %.4f\nfail-to-pass:  %d/%d\npass-to-pass:  %d/%d\nscore:         %s\n",
		r.State.ID, s.Task, s.TaskVersion, s.Suite, s.Reward, s.FailToPass.Passed, s.FailToPass.Total, s.PassToPass.Passed, s.PassToPass.Total, g.Path)
	return ExitDone
}
