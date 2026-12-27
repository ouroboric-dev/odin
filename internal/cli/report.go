package cli

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/report"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// report runs ygg run report: it writes report.md into the run's folder (spec §10.3). With --commit it also commits
// a copy as docs/runs/<run-id>.md, the one file, because a project ignores the run folder.
func (c *command) report(args []string) int {
	var commit, redactIt bool
	var output string
	f, pos, ok := c.parse("run report", args, -1, func(fs *flag.FlagSet, f *flags) {
		fs.BoolVar(&commit, "commit", false, "also commit a copy as docs/runs/<run-id>.md (not for a run that works in a copy)")
		fs.BoolVar(&redactIt, "redact", false, "print the run's evidence with secrets redacted, and write no file")
		fs.StringVar(&output, "output", "", "with --redact, a run's output file whose last 80 lines are added")
		fs.StringVar(&f.config, "config", "", "with --redact, a factory config: add what ygg doctor prints")
	})
	if !ok {
		return ExitRefused
	}
	if redactIt && commit {
		return c.refuse(fmt.Errorf("--redact writes no file: it cannot go with --commit"))
	}
	if !redactIt && (output != "" || f.config != "") {
		return c.refuse(fmt.Errorf("--output and --config are for --redact"))
	}
	if len(pos) > 1 || (!redactIt && len(pos) != 1) {
		shell.Tell(c.err, "ygg run report: want one run id, got %d\n%s", len(pos), shell.Own(usage))
		return ExitRefused
	}
	if len(pos) == 1 {
		if err := c.findRun(f, pos[0]); err != nil {
			return c.refuse(err)
		}
	}
	if commit && f.place.InCopy() {
		// The commit would be one of the copy, which no branch of the operator's gets.
		return c.refuse(fmt.Errorf("run %s works in a copy, and --commit would commit the report there: run %s, then copy %s to %s and commit it",
			pos[0], run.Command("", "run report", pos[0]), filepath.Join(run.Dir(f.place.Dir, pos[0]), "report.md"), filepath.Join(f.place.Project, "docs", "runs", pos[0]+".md")))
	}
	if !redactIt { // reportRedact learns every config of the run before a kept update asks for a token
		c.sendPending(f.project, pos[0])
	}
	project, err := filepath.Abs(f.project)
	if err != nil {
		return c.refuse(err)
	}
	if redactIt {
		id := ""
		if len(pos) == 1 {
			id = pos[0]
		}
		return c.reportRedact(project, id, f.config, output)
	}
	dir, err := oneRun(project, pos[0])
	if err != nil {
		return c.refuse(err)
	}
	m, err := metrics.Collect(dir)
	if err != nil {
		return c.refuse(err)
	}
	st, err := run.LoadStateToRead(dir)
	if err != nil {
		return c.refuse(err)
	}
	var b bytes.Buffer
	if err := report.Write(&b, m, st); err != nil {
		return c.refuse(err)
	}
	path := filepath.Join(dir, "report.md")
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		return c.refuse(err)
	}
	shell.Tell(c.out, "report: %s\n", path)
	if !commit {
		c.beware(project, f.place.Project, path, b.Bytes(), []string{"."}) // for a run in a copy a person takes it from there
		return ExitDone
	}
	rel := filepath.Join("docs", "runs", pos[0]+".md")
	if err := os.MkdirAll(filepath.Join(project, "docs", "runs"), 0o755); err != nil {
		return c.refuse(err)
	}
	if err := os.WriteFile(filepath.Join(project, rel), b.Bytes(), 0o644); err != nil {
		return c.refuse(err)
	}
	if _, err := git.Run(c.ctx, project, "add", "--", rel); err != nil {
		return c.refuse(err)
	}
	if _, err := git.Run(c.ctx, project, "commit", "-q", "-m", "Report of run "+pos[0], "--", rel); err != nil {
		return c.refuse(err)
	}
	shell.Tell(c.out, "committed: %s\n", rel)
	c.beware(project, project, rel, b.Bytes(), []string{"."})
	return ExitDone
}
