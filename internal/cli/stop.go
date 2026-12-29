package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/waiter"
)

// stopTime is how long ygg run stop looks for the end of the process that it asked.
const stopTime = 10 * time.Second

// runStop runs ygg run stop: it ends the process that stays for a run, whether that one waits or works.
func (c *command) runStop(args []string) int {
	f, pos, ok := c.parse("run stop", args, 1, nil)
	if !ok {
		return ExitRefused
	}
	id := pos[0]
	if !run.ValidID(id) {
		return c.refuse(fmt.Errorf("%q is not a run id", id))
	}
	if err := c.findRun(f, id); err != nil {
		return c.refuse(err)
	}
	dir := run.Dir(f.project, id)
	held, err := waited(dir)
	if err != nil {
		return c.refuse(err)
	}
	status := run.Command(f.named(), "view status", id)
	if !held && !waiter.Working(dir) {
		why := "no ygg waits for run " + id + " or works on it, so there is nothing to stop"
		if other := holderOfRun(dir); other != "" {
			why = other + " works on run " + id + ", and ygg run stop does not reach it: stop it with Ctrl-C where it runs"
		}
		return c.refuse(errors.New(why + ". This shows the run: " + status))
	}
	working := waiter.Working(dir)
	if err := waiter.Halt(dir); err != nil {
		return c.refuse(err)
	}
	for until := time.Now().Add(stopTime); ; time.Sleep(defaultWaits().poll / 4) {
		if held, known := waiter.Held(dir); known && !held && !waiter.Working(dir) {
			if working && stoppedInWork(dir) {
				shell.Tell(c.out, "The work on run %s was stopped, and the process that stayed for it has ended.\nThis goes on with it: %s\n",
					id, run.Command(f.named(), "run resume", id))
			} else {
				shell.Tell(c.out, "The process that stayed for run %s has ended.\n", id)
			}
			shell.Tell(c.out, "This shows the run: %s\n", status)
			return ExitDone
		}
		if c.ctx.Err() != nil || !time.Now().Before(until) {
			why := "It does not react: it may be suspended."
			if waiter.Working(dir) {
				why = "It is still ending its work, which can take some minutes. If it stays so, it may be suspended."
			}
			shell.Tell(c.err, "ygg: the process that stays for run %s was asked to stop and has not ended yet. %s This shows the run: %s\n", id, why, status)
			return ExitFailed
		}
	}
}

// stoppedInWork says whether the run in dir, whose process was stopped while it worked, has work left to go on with: it
// reached no stop and no end.
func stoppedInWork(dir string) bool {
	s, err := run.LoadStateToRead(dir)
	return err == nil && (s.Status == run.StatusFailed || s.Status == run.StatusRunning)
}

// holderOfRun is the process that holds the lock of the run in dir, "" when none does.
func holderOfRun(dir string) string {
	if held, known := run.Locked(dir); !held || !known {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(dir, "lock"))
	fields := strings.Fields(string(data))
	if err == nil && len(fields) == 2 {
		if pid, err := strconv.Atoi(fields[0]); err == nil {
			return "process " + strconv.Itoa(pid)
		}
	}
	return "a process"
}
