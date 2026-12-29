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
		return c.refuse(errors.New("no ygg process of run " + id + " stays for it, so there is none to stop" + holderOfRun(dir) + ": " + status + " shows the run"))
	}
	if err := waiter.Halt(dir); err != nil {
		return c.refuse(err)
	}
	for until := time.Now().Add(stopTime); ; time.Sleep(defaultWaits().poll / 4) {
		if held, known := waiter.Held(dir); known && !held && !waiter.Working(dir) {
			shell.Tell(c.out, "The process that stayed for run %s has ended. This shows the run: %s\n", id, status)
			return ExitDone
		}
		if c.ctx.Err() != nil || !time.Now().Before(until) {
			shell.Tell(c.err, "ygg: the process that stays for run %s was asked to stop and has not ended. It may be suspended. This shows the run: %s\n", id, status)
			return ExitFailed
		}
	}
}

// holderOfRun names the process that holds the lock of the run in dir, "" when none does.
func holderOfRun(dir string) string {
	if held, known := run.Locked(dir); !held || !known {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(dir, "lock"))
	fields := strings.Fields(string(data))
	if err == nil && len(fields) == 2 {
		if pid, err := strconv.Atoi(fields[0]); err == nil {
			return "; process " + strconv.Itoa(pid) + " holds the run's lock, and ygg run stop does not reach it"
		}
	}
	return "; a process holds the run's lock, and ygg run stop does not reach it"
}
