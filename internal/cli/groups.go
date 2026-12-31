package cli

import (
	"fmt"
	"github.com/ouroboric-dev/odin/internal/shell"
	"strings"
)

// findNote says where a command with a run id looks for the run.
const findNote = "A command with a <run-id> works from any folder: it takes the run's copy in the work folder, else the run in place in the project at or above the current folder that holds it; when two hold it, it takes none.\n" +
	"With --project, a run in place in that folder comes first, then a copy whose project it is."

// groupNotes is the sentence each group adds to its help, after its command lines.
var groupNotes = map[string]string{
	"project":   "ygg project init writes one product's root files (compose.yaml, Makefile, .env.example).\nEach ygg project subcommand acts on the tree that --project names (or the project the current folder is in) and on nothing outside it.",
	"dashboard": "ygg dashboard workspace: a workspace is the operator's own slice of projects for the dashboard; it is not the work folder.",
	"run":       "With no --project, a new run takes the nearest folder at or above the current one that holds umbrella.yaml.\nWith no --config, it reads factory.yaml in the current folder, else the one in the work folder of ygg init, and prints both paths.\nA factory.yaml found so inside a project is used only when it is committed and unchanged, and not on a run's branch; --config names any other.\n" + findNote,
	"view":      findNote + "\nygg view status prints the project of the run and the folder of its records.",
	"layers": "Both work on the repository that holds the current folder. They read no factory.yaml, change no file of the repository, and fetch the layers above it with your git settings.\n" +
		"check: a line for each rule that is broken, each limit that is loosened and each link that is missing; --children checks every repository below too, and --parent names the one that must be the parent.\n" +
		"It exits with 0 when there is no problem, 1 when there is one, and 2 when it could not check all.\n" +
		"show: the chain, the rules, the merged data and the exceptions in force, each with the layer that it comes from.",
	"endpoint": "ygg endpoint models asks an endpoint of factory.yaml for its list of models, and prints an entry for each, to paste into that file. It changes no file and costs nothing.\n" +
		"It sends no credential, so an endpoint that wants one for its list cannot be asked. What the list does not say is printed as missing, for you to write.",
	"models": "preset, server, sources, image and build are advanced.",
}

const treeOnly = "acts on the tree that --project names (or the project the current folder is in) and on nothing outside it."

// subHelp is the sentence a subcommand adds to the usage of its flags.
var subHelp = map[string]string{
	"project sync":       "fast-forwards the project's leaves to origin's main; it " + treeOnly,
	"project guardrails": "lists the guarded paths of each repository; it " + treeOnly,
	"project init":       "writes one product's root files (compose.yaml, Makefile, .env.example); it acts on the umbrella folder and its leaves, and on nothing outside them.",
	"run stop":           "ends the process that stays for a run: it ends a wait, and stops a run that the process works on as Ctrl-C does, so that a resume starts its node again. It stops no run that a command without such a process works on, and names that process.",
	"run push": "pushes the branch ygg/<run-id> of each repository that the run changed: from your repository to its remote origin (its only remote when there is no origin), and a leaf that is not checked out to its address in .gitmodules. " +
		"It works for a run that is done and for one that waits and delivered a part. It is for you to run: the push has your own git settings, credentials and ssh, can ask in the terminal, and no other command of ygg pushes. " +
		"Nothing is forced, no other branch and no tag goes, and no hook runs. A setting in GIT_CONFIG_COUNT or GIT_CONFIG_PARAMETERS does not count: a credential helper belongs in a config file.",
	"project deps bump": "moves one package to one version, canary first; it " + treeOnly,
}

// groupLines returns the command lines of usage that belong to the group.
func groupLines(group string) []string {
	var out []string
	for _, l := range strings.Split(usage, "\n") {
		if f := strings.Fields(l); len(f) > 1 && f[0] == "ygg" && f[1] == group {
			out = append(out, l)
		}
	}
	return out
}

// groupHelp is what ygg <group> --help prints.
func groupHelp(group string) string {
	s := "usage:\n" + strings.Join(groupLines(group), "\n") + "\n"
	if n := groupNotes[group]; n != "" {
		s += n + "\n"
	}
	return s
}

// isHelp reports whether a is one of the words that ask for help.
func isHelp(a string) bool { return a == "--help" || a == "-h" || a == "help" }

// group dispatches ygg <group> <sub> to subs. A help word prints the group's lines to standard output; an unknown
// subcommand names itself, prints them to standard error and refuses. bare, when not nil, takes no subcommand, or a
// first argument that starts with a dash.
func (c *command) group(name string, args []string, subs map[string]func([]string) int, bare func([]string) int) int {
	if len(args) > 0 && isHelp(args[0]) {
		fmt.Fprint(c.out, groupHelp(name))
		return ExitDone
	}
	if bare != nil && (len(args) == 0 || strings.HasPrefix(args[0], "-")) {
		return bare(args)
	}
	if len(args) > 0 {
		if f, ok := subs[args[0]]; ok {
			return f(args[1:])
		}
		shell.Tell(c.err, "ygg %s: unknown subcommand %q\n", name, args[0])
	}
	fmt.Fprint(c.err, groupHelp(name))
	return ExitRefused
}

func (c *command) runGroup(args []string) int {
	code := c.group("run", args, map[string]func([]string) int{
		"start": c.runStart, "resume": c.resume, "approve": c.approve, "reject": c.reject, "retry": c.retry, "review": c.review, "stop": c.runStop,
		"grade": c.grade, "score": c.score, "record": c.record, "report": c.report, "push": c.runPush, "rm": c.runsRm, "clean": c.runClean,
	}, c.runStart)
	if c.second != nil {
		c.second.signals.doing(nil) // the command's work is over: a signal now ends the wait
	}
	c.stay(code) // the command has returned: it closed the run and let go of its locks
	return code
}

func (c *command) viewGroup(args []string) int {
	return c.group("view", args, map[string]func([]string) int{"status": c.status, "metrics": c.metrics, "board": c.board}, nil)
}

func (c *command) backlogGroup(args []string) int {
	return c.group("backlog", args, map[string]func([]string) int{"list": c.backlogList, "get": c.backlogGet, "add": c.backlogAdd, "update": c.backlogUpdate, "delete": c.backlogDelete}, nil)
}

func (c *command) endpointGroup(args []string) int {
	return c.group("endpoint", args, map[string]func([]string) int{"models": c.endpointModels}, nil)
}

func (c *command) libraryGroup(args []string) int {
	return c.group("library", args, map[string]func([]string) int{"pin": c.pin}, nil)
}

func (c *command) dashboardGroup(args []string) int {
	return c.group("dashboard", args, map[string]func([]string) int{
		"serve":      func(a []string) int { return c.dashboardDo("", a) },
		"url":        func(a []string) int { return c.dashboardDo("url", a) },
		"rotate-key": func(a []string) int { return c.dashboardDo("rotate-key", a) },
		"workspace":  c.workspace,
	}, func([]string) int {
		fmt.Fprint(c.err, groupHelp("dashboard"))
		return ExitRefused
	})
}
