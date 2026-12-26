package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/backlog"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runindex"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// metrics runs ygg view metrics: the figures of spec §10.2 for one run, or for the runs between two ids (A..B). It
// reads the run's folder and writes nothing. --json prints the same figures as JSON, for a tool.
func (c *command) metrics(args []string) int {
	ledgerGiven := slices.ContainsFunc(args, isLedgerArg)
	if i := slices.Index(args, "--compare"); i >= 0 {
		if slices.Contains(args, "--repair-path") {
			return c.refuse(errors.New("--repair-path reads one run: it can't go with --compare"))
		}
		if ledgerGiven {
			return c.refuse(errors.New("--ledger reads one file: it can't go with --compare"))
		}
		return c.compare(slices.Delete(slices.Clone(args), i, i+1))
	}
	f, pos, ok := c.parse("view metrics", args, -1, func(fs *flag.FlagSet, f *flags) {
		fs.BoolVar(&f.json, "json", false, "print JSON, not text")
		fs.BoolVar(&f.repairPath, "repair-path", false, "print the repair path verdict of one run")
		fs.StringVar(&f.ledger, "ledger", "", "read the ledger file at this path, in place of a run")
		fs.StringVar(&f.config, "config", "", "print the per_run dollar cap of this factory config beside the spend")
	})
	if !ok {
		return ExitRefused
	}
	var perRunCap *metrics.PerRunCap
	if f.config != "" {
		cp, err := metrics.ReadPerRunCap(f.config)
		if err != nil {
			return c.refuse(err)
		}
		perRunCap = &cp
	}
	if f.set["ledger"] {
		if f.set["repair-path"] {
			return c.refuse(errors.New("--ledger can't go with --repair-path"))
		}
		return c.ledgerCost(f, pos, perRunCap)
	}
	if len(pos) != 1 {
		shell.Tell(c.err, "ygg view metrics: want 1 argument(s), got %d\n%s", len(pos), shell.Own(usage))
		return ExitRefused
	}
	if f.repairPath && (strings.Contains(pos[0], "..") || f.json) {
		return c.refuse(errors.New("--repair-path reads one run id: it can't go with a range or --json"))
	}
	if err := c.findRun(f, pos[0]); err != nil {
		return c.refuse(err)
	}
	project, err := filepath.Abs(f.project)
	if err != nil {
		return c.refuse(err)
	}
	dirs, err := c.runDirs(project, pos[0])
	if err != nil {
		return c.refuse(err)
	}
	var runs []*metrics.Run
	for _, dir := range dirs {
		r, err := metrics.Collect(dir)
		if err != nil {
			return c.refuse(err)
		}
		runs = append(runs, r)
	}
	single := !strings.Contains(pos[0], "..")
	switch {
	case f.json && single:
		// The experiment record: the same document ygg run record writes.
		b, err := metrics.Encode(runs[0])
		if err != nil {
			return c.refuse(err)
		}
		fmt.Fprint(c.out, string(b))
	case f.json:
		return c.printJSON(runs)
	case single:
		if perRunCap != nil {
			runs[0].WriteTextWithCap(c.out, *perRunCap)
		} else {
			runs[0].WriteText(c.out)
		}
		if f.repairPath {
			metrics.WriteRepairPath(c.out, runs[0].RepairPath)
			if !runs[0].RepairPath.Complete() {
				return ExitFailed
			}
		}
	default:
		metrics.WriteRange(c.out, runs, sharedIDs(dirs)...)
	}
	return ExitDone
}

// isLedgerArg says whether arg is the --ledger flag, in any of its spellings.
func isLedgerArg(arg string) bool {
	for _, p := range []string{"--ledger", "-ledger"} {
		if arg == p || strings.HasPrefix(arg, p+"=") {
			return true
		}
	}
	return false
}

// ledgerCost runs ygg view metrics --ledger FILE: the ygg-cost lines of a ledger file at any path. It needs no project
// and no run, does not check the hash chain, and writes nothing.
func (c *command) ledgerCost(f *flags, pos []string, perRunCap *metrics.PerRunCap) int {
	switch {
	case f.ledger == "":
		return c.refuse(errors.New("--ledger needs the path of a ledger file"))
	case len(pos) > 0:
		return c.refuse(errors.New("--ledger reads a file in place of a run: it takes no run id or range"))
	case f.set["json"]:
		return c.refuse(errors.New("--ledger can't go with --json"))
	case f.set["project"]:
		return c.refuse(errors.New("--ledger needs no project: it can't go with --project"))
	}
	lines, err := metrics.ReadLedgerFile(f.ledger)
	if err != nil {
		return c.refuse(fmt.Errorf("cannot read the ledger %s: %w", f.ledger, err))
	}
	metrics.WriteCost(c.out, lines)
	if perRunCap != nil {
		metrics.WriteCapLine(c.out, *perRunCap)
	}
	events := make([]gungnir.Event, len(lines))
	for i, l := range lines {
		events[i] = l.Event
	}
	verdict := metrics.RepairPath(events)
	metrics.WriteRepairPath(c.out, verdict)
	if !verdict.Complete() {
		return ExitFailed
	}
	return ExitDone
}

func (c *command) printJSON(v any) int {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return c.refuse(err)
	}
	fmt.Fprintln(c.out, string(backlog.EscapeJSON(b)))
	return ExitDone
}

// oneRun is the folder of run id of project, which must exist.
func oneRun(project, id string) (string, error) {
	if from, to, isRange := strings.Cut(id, ".."); isRange && run.ValidID(from) && run.ValidID(to) {
		return "", errNotOneRun(id)
	}
	if !run.ValidID(id) {
		return "", fmt.Errorf("%q is not a run id", id)
	}
	dir := run.Dir(project, id)
	if _, err := os.Stat(dir); err != nil {
		return "", fmt.Errorf("project %s has no run %s", project, id)
	}
	return dir, nil
}

// sharedIDs is, for each of the run folders dirs, the project folder that it is in when another of them has the same id, as
// a run in place and one in a copy can, else "".
func sharedIDs(dirs []string) []string {
	times := map[string]int{}
	for _, dir := range dirs {
		times[filepath.Base(dir)]++
	}
	out := make([]string, len(dirs))
	for i, dir := range dirs {
		if times[filepath.Base(dir)] > 1 {
			out[i] = runindex.ProjectOf(dir)
		}
	}
	return out
}

// runDirs resolves "ID" to the folder of that run, and "A..B" to those of every run of the project, in place or in a
// copy, whose id is from A to B, in order. Ids start with the time the run began, so their order is the order the runs
// began in.
func (c *command) runDirs(project, spec string) ([]string, error) {
	from, to, isRange := strings.Cut(spec, "..")
	if !isRange {
		dir, err := oneRun(project, spec)
		return []string{dir}, err
	}
	if !run.ValidID(from) || !run.ValidID(to) {
		return nil, fmt.Errorf("%q is not a range of two run ids (A..B)", spec)
	}
	if from > to {
		return nil, fmt.Errorf("the range %s is backwards: %s began after %s", spec, from, to)
	}
	runs, err := c.projectRuns(project)
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, r := range runs {
		if r.ID >= from && r.ID <= to {
			dirs = append(dirs, r.Records())
		}
	}
	if len(dirs) == 0 {
		return nil, fmt.Errorf("project %s has no run from %s to %s", project, from, to)
	}
	return dirs, nil
}

func errNotOneRun(spec string) error {
	return fmt.Errorf("%q is not one run id: compare takes two ids, not a range", spec)
}
