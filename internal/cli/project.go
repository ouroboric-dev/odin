package cli

// project dispatches ygg project <subcommand>.
func (c *command) project(args []string) int {
	return c.group("project", args, map[string]func([]string) int{
		"init": c.starter, "sync": c.projectSync, "deps": c.deps, "guardrails": c.projectGuardrails,
	}, nil)
}
