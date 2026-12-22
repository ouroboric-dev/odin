package cli

import "fmt"

const projectUsage = "usage: ygg project sync [--project <dir>] [--depth <n>] [--dry-run]\n       ygg project guardrails [--project <dir>]\n"

// project dispatches ygg project <subcommand>.
func (c *command) project(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(c.err, projectUsage)
		return ExitRefused
	}
	switch args[0] {
	case "sync":
		return c.projectSync(args[1:])
	case "guardrails":
		return c.projectGuardrails(args[1:])
	}
	fmt.Fprintf(c.err, "ygg project: unknown subcommand %q\n%s", args[0], projectUsage)
	return ExitRefused
}
