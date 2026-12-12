// Command impeccable-fixture generates the runs that Impeccable's judges of the graph viewer are served (impeccable
// records with their context, design §9.2). A fixture is named <id>/<version> and kept as a template; generate turns
// it into a real project, store and factory.yaml from the clock, and prints the ygg graph command that serves it.
//
//	impeccable-fixture generate <fixtures dir> <id>/<version> --state NAME [--since DURATION] [--port N] --out DIR
//
// --since is the time from the run's last event to now, a Go duration with d for days (1d15h, 2h, 0); without it,
// the state's own. --port is the port the printed command serves on, 0 for a free one. --out is a folder that does
// not exist or is empty. Besides the run, DIR/visit.json holds the page's record of the operator's last look.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ouroboric-dev/odin/internal/fixture"
)

const usage = "usage: impeccable-fixture generate <fixtures dir> <id>/<version> --state NAME [--since DURATION] [--port N] --out DIR\n"

func main() { os.Exit(cli(os.Args[1:], os.Stdout, os.Stderr, time.Now)) }

// cli runs the command with args and returns its exit code: 0 done, 1 failed, 2 refused for its arguments.
func cli(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	if len(args) == 0 || args[0] != "generate" {
		fmt.Fprint(stderr, usage)
		return 2
	}
	return generate(args[1:], stdout, stderr, clock)
}

func generate(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	var state, sinceText, out string
	var port int
	fs := flag.NewFlagSet("impeccable-fixture generate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&state, "state", "", "the state of the run to generate")
	fs.StringVar(&sinceText, "since", "", "the time from the run's last event to now (default: the state's)")
	fs.IntVar(&port, "port", 0, "the port of the printed ygg graph command; 0 takes a free one")
	fs.StringVar(&out, "out", "", "the folder to write, new or empty")
	// Flags may come before, between or after the two arguments.
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return 2
		}
		if args = fs.Args(); len(args) == 0 {
			break
		}
		pos, args = append(pos, args[0]), args[1:]
	}
	refuse := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "impeccable-fixture: "+format+"\n%s", append(a, usage)...)
		return 2
	}
	switch {
	case len(pos) != 2:
		return refuse("want 2 arguments, got %d", len(pos))
	case state == "":
		return refuse("--state is required")
	case out == "":
		return refuse("--out is required")
	case port < 0 || port > 65535:
		return refuse("--port %d is no port", port)
	}
	since := time.Duration(-1)
	if sinceText != "" {
		var err error
		if since, err = fixture.ParseDuration(sinceText); err != nil {
			return refuse("--since: %v", err)
		}
	}
	id, version, ok := strings.Cut(pos[1], "/")
	if n, err := strconv.Atoi(version); !ok || err != nil || n < 1 || strconv.Itoa(n) != version || id == "" ||
		strings.ContainsAny(id, `/\`) || strings.HasPrefix(id, ".") {
		return refuse("%q is no fixture name; want <id>/<version>, such as waiting-contract-gate/1", pos[1])
	}
	t, err := fixture.Load(filepath.Join(pos[0], id, version))
	if err != nil {
		fmt.Fprintf(stderr, "impeccable-fixture: %v\n", err)
		return 1
	}
	if t.ID != id || strconv.Itoa(t.Version) != version {
		fmt.Fprintf(stderr, "impeccable-fixture: the fixture in %s names itself %s/%d, not %s\n", t.Dir, t.ID, t.Version, pos[1])
		return 1
	}
	now := clock().UTC().Truncate(time.Millisecond)
	if err := fixture.Generate(t, state, since, now, out); err != nil {
		fmt.Fprintf(stderr, "impeccable-fixture: %v\n", err)
		return 1
	}
	dir, err := filepath.Abs(out)
	if err != nil {
		fmt.Fprintf(stderr, "impeccable-fixture: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "ygg graph --port %d --project %s --run %s --config %s\n",
		port, filepath.Join(dir, "proj"), t.Run, filepath.Join(dir, "factory.yaml"))
	return 0
}
