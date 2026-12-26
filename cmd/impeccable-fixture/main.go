// Command impeccable-fixture generates the runs that Impeccable's judges of the graph viewer are served (impeccable
// records with their context, design §9.2). A fixture is named <id>/<version> and kept as a template; generate turns
// it into a real project, store and factory.yaml from the clock, and prints the ygg graph command that serves it.
// capture turns a real run into a fixture. hold keeps a generated run's lock, as a ygg at work on it does.
//
//	impeccable-fixture generate <fixtures dir> <id>/<version> --state NAME [--since DURATION] [--port N] --out DIR
//	impeccable-fixture capture --project DIR --run ID --store DIR --out DIR --id ID [--version N] --description TEXT
//	    --state NAME [--since DURATION] [--last-visit NAME=DURATION] [--comment TEXT] [--include DIR=STORE_SUBDIR]...
//	    [--exclude PATH]... [--config FILE] [--map OLD=NEW]...
//	impeccable-fixture hold <run dir>
//
// generate: --since is the time from the run's last event to now, a Go duration with d for days (1d15h, 2h, 0);
// without it, the state's own. --port is the port the printed command serves on, 0 for a free one. --out is a folder
// that does not exist or is empty. Besides the run, DIR/visit.json holds the page's record of the operator's last
// look.
//
// capture: the run --run of the project --project, whose factory.yaml and packs are in --store, becomes the fixture
// folder --out (<fixtures dir>/<id>/<version>), new or empty. --state names the state the run is in, with --since its
// default since (without it, the time from the run's last event to now, to the second). --last-visit is when the
// operator last looked, from the run's start (without it, last-event, at the run's last event). --comment is written
// above fixture.yaml, each of its lines a comment line. --include, which may be given more than once, copies a folder
// the run reads outside the project and the store (a scripted role's script) into the fixture's store/STORE_SUBDIR, and
// writes its paths there. --exclude, which may be given more than once, leaves a file or folder of the run's folder out
// of the fixture (transcripts, sandbox files, logs), before the rewrite and the refusal. --config is the factory.yaml
// the fixture carries, in place of the run's config_path (a copied run still names the first run's): config_path is
// written as the fixture's, and a hash of the run's file, when it is there, as the hash of the fixture's. --map, which
// may be given more than once, writes a folder or file the run names outside the project and the store (OLD, absolute)
// as a place of the fixture (NEW: proj, store/realms, . for its root), and copies nothing from it: a realm folder under
// it stays out of the fixture, and a realm folder outside the store that no --map covers is refused. Warnings go to
// stderr; capture refuses, and writes nothing, when the fixture would name a home folder, a session id, a scratchpad
// path, the web app or a session trailer.
//
// hold: takes the lock of the run in <run dir> (<DIR>/proj/.factory/runs/<id>), prints "holding <run dir>", and keeps
// it until SIGTERM or SIGINT; then it lets go and exits 0. While it holds the lock, a run whose run.json says running
// reads as running on the page; without it, as interrupted. A lock another process holds fails (exit 1).
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ouroboric-dev/odin/internal/fixture"
	"github.com/ouroboric-dev/odin/internal/shell"
)

const usage = "usage: impeccable-fixture generate <fixtures dir> <id>/<version> --state NAME [--since DURATION] [--port N] --out DIR\n" +
	"       impeccable-fixture capture --project DIR --run ID --store DIR --out DIR --id ID [--version N] --description TEXT\n" +
	"           --state NAME [--since DURATION] [--last-visit NAME=DURATION] [--comment TEXT] [--include DIR=STORE_SUBDIR]...\n" +
	"           [--exclude PATH]... [--config FILE] [--map OLD=NEW]...\n" +
	"       impeccable-fixture hold <run dir>\n"

func main() { os.Exit(cli(os.Args[1:], os.Stdout, os.Stderr, time.Now)) }

// cli runs the command with args and returns its exit code: 0 done, 1 failed, 2 refused for its arguments.
func cli(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	switch {
	case len(args) > 0 && args[0] == "generate":
		return generate(args[1:], stdout, stderr, clock)
	case len(args) > 0 && args[0] == "capture":
		return capture(args[1:], stdout, stderr, clock)
	case len(args) > 0 && args[0] == "hold":
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
		defer stop()
		return hold(ctx, args[1:], stdout, stderr)
	}
	fmt.Fprint(stderr, usage)
	return 2
}

func capture(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	var project, runID, store, out, sinceText, lastVisit string
	o := fixture.Options{Warn: stderr}
	fs := flag.NewFlagSet("impeccable-fixture capture", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&project, "project", "", "the run's project")
	fs.StringVar(&runID, "run", "", "the run's id")
	fs.StringVar(&store, "store", "", "the folder of the run's factory.yaml and packs")
	fs.StringVar(&out, "out", "", "the fixture's folder, <fixtures dir>/<id>/<version>, new or empty")
	fs.StringVar(&o.ID, "id", "", "the fixture's id")
	fs.IntVar(&o.Version, "version", 1, "the fixture's version")
	fs.StringVar(&o.Description, "description", "", "what the run is, in a line")
	fs.StringVar(&o.Comment, "comment", "", "lines written above fixture.yaml as comments")
	fs.StringVar(&o.State, "state", "", "the name of the state the run is in")
	fs.StringVar(&sinceText, "since", "", "the state's default since (default: the time from the run's last event to now)")
	fs.StringVar(&lastVisit, "last-visit", "", "NAME=DURATION: when the operator last looked, from the run's start (default: at the last event)")
	fs.Func("include", "DIR=STORE_SUBDIR: a folder outside the project and the store that the run reads, copied into the fixture's store/STORE_SUBDIR (repeatable)",
		func(v string) error {
			dir, sub, ok := strings.Cut(v, "=")
			if !ok || dir == "" || sub == "" {
				return fmt.Errorf("want DIR=STORE_SUBDIR, such as /srv/scripts=scripts")
			}
			o.Include = append(o.Include, fixture.Include{Dir: dir, Sub: sub})
			return nil
		})
	fs.Func("exclude", "PATH: a file or folder of the run's folder, .factory/runs/<run>/, that the fixture leaves out (repeatable)",
		func(v string) error {
			o.Exclude = append(o.Exclude, v)
			return nil
		})
	fs.StringVar(&o.Config, "config", "", "the factory.yaml the fixture carries (default: the run's config_path)")
	fs.Func("map", "OLD=NEW: a folder or file the run names outside the project and the store, written as a place of the fixture, such as proj or store/realms (repeatable)",
		func(v string) error {
			old, place, ok := strings.Cut(v, "=")
			if !ok || old == "" || place == "" {
				return fmt.Errorf("want OLD=NEW, such as /srv/umbrella/helheim-go=store/realms")
			}
			o.Map = append(o.Map, fixture.Map{Old: old, New: place})
			return nil
		})
	if err := fs.Parse(args); err != nil {
		return 2
	}
	refuse := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "impeccable-fixture: "+format+"\n%s", append(a, usage)...)
		return 2
	}
	switch {
	case fs.NArg() > 0:
		return refuse("capture takes no arguments, only flags; got %q", fs.Args())
	case project == "" || runID == "" || store == "" || out == "":
		return refuse("--project, --run, --store and --out are required")
	case o.ID == "" || o.Description == "" || o.State == "":
		return refuse("--id, --description and --state are required")
	}
	o.Since = -1
	if sinceText != "" {
		var err error
		if o.Since, err = fixture.ParseDuration(sinceText); err != nil {
			return refuse("--since: %v", err)
		}
	}
	if lastVisit != "" {
		name, at, ok := strings.Cut(lastVisit, "=")
		d, err := fixture.ParseDuration(at)
		if !ok || err != nil {
			return refuse("--last-visit %q: want NAME=DURATION, such as at-plan-gate=1h30m", lastVisit)
		}
		o.LastVisit, o.LastVisitAt = name, d
	}
	o.Now = clock().UTC()
	if err := fixture.Capture(project, runID, store, out, o); err != nil {
		fmt.Fprintf(stderr, "impeccable-fixture: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "captured %s\n", out)
	return 0
}

// hold keeps the lock of the run in args[0] until ctx ends.
func hold(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || args[0] == "" || strings.HasPrefix(args[0], "-") {
		fmt.Fprintf(stderr, "impeccable-fixture: hold takes one argument, the run's folder\n%s", usage)
		return 2
	}
	if err := fixture.Hold(ctx, args[0], stdout); err != nil {
		fmt.Fprintf(stderr, "impeccable-fixture: %v\n", err)
		return 1
	}
	return 0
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
	fmt.Fprintln(stdout, shell.Line("ygg", "graph", "--port", strconv.Itoa(port), "--project", filepath.Join(dir, "proj"), "--run", t.Run, "--config", filepath.Join(dir, "factory.yaml")))
	return 0
}
