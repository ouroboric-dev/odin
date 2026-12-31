package cli

import (
	"errors"
	"flag"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir/agent"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/endpoint"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// askList asks an endpoint for its list of models. The tests put a stand-in here, so that none asks a server of the
// operator's.
var askList = endpoint.List

// endpointModels runs ygg endpoint models: it prints entries for the config from the list of one endpoint. All that is
// no entry is a comment of YAML, so that the whole output can be pasted.
func (c *command) endpointModels(args []string) int {
	f, pos, ok := c.parse("endpoint models", args, 1, func(fs *flag.FlagSet, f *flags) {
		fs.StringVar(&f.config, "config", "", "the factory config, the one `file` that is tried (default factory.yaml in the current folder, else the one in the work folder of ygg init)")
	})
	if !ok {
		return ExitRefused
	}
	var err error
	if f.config, err = foundConfig(f.set["config"], f.config); err != nil {
		return c.refuse(err)
	}
	cfg, err := loadFactory(f.config)
	if err != nil {
		return c.refuse(err)
	}
	name := pos[0]
	if name == schema.EndpointClaude {
		return c.refuse(errors.New("claude needs no models in the config: write claude: {} under endpoints, and name the model in a role, such as {agent: claude-code, model: opus}"))
	}
	e, has := cfg.Endpoints[name]
	if !has {
		known := false
		if e, known = schema.KnownEndpoint(name); !known { // the name is not shown: it may be an address with a password
			shell.Tell(c.err, "ygg: %s has no such endpoint; it has %s. Write yours there first, such as these lines, and give its name:\n"+
				"endpoints:\n  home:\n    url: http://127.0.0.1:8080/v1\n    paid: false\n", f.config, named(slices.Sorted(maps.Keys(cfg.Endpoints))))
			return ExitRefused
		}
	}
	answer, err := askList(c.ctx, name, e)
	if errors.Is(err, endpoint.ErrNoList) {
		err = fmt.Errorf("%w. Write its models by hand: under models, <name>: {as: <the server's name for it>, context: <tokens>, output: <tokens>}, and a price where the endpoint is paid", err)
	}
	if err != nil {
		shell.Tell(c.err, "ygg: endpoints.%s: %v\n", name, err)
		if answer.Here {
			shell.Tell(c.err, "# A run refuses the url of %s, which %s.\n", name, leadsHere(name))
		}
		return ExitFailed
	}
	list := answer.Models
	entries, left := endpoint.Entries(e.Paid, list, func(model string) error { return run.CheckSentName(agent.KindOf(name), model) })
	if entries == "" {
		shell.Tell(c.err, "ygg: endpoints.%s: its list has no model that a run could use\n", name)
		for _, l := range left {
			shell.Tell(c.err, "Left out %q: %s\n", l.Name, l.Why)
		}
		return ExitFailed
	}
	n := strings.Count(entries, "\n        as: ")
	models := "models"
	if n == 1 {
		models = "model"
	}
	shell.Tell(c.out, "# %d %s of the endpoint %s, by its own list, which ygg asked for with no credential.\n", n, models, name)
	if has {
		shell.Tell(c.out, "# Paste the lines below, or some of the models, at the end of the entry %s, under endpoints, in %s\n"+
			"# When the entry has \"models:\" already, paste the models alone, below that line.\n"+
			"# An entry in braces, as {url: ...}, has to be written as lines first.\n", name, f.config)
	} else {
		shell.Tell(c.out, "# There is no entry %s yet. Paste the lines below, or some of the models, in %s\n"+
			"# When it has \"endpoints:\" already, leave that line out, and paste the rest below it.\nendpoints:\n  %s:\n", name, f.config, name)
	}
	for _, line := range strings.Split(strings.TrimSuffix(entries, "\n"), "\n") {
		shell.Tell(c.out, "%s\n", line)
	}
	if answer.Here {
		shell.Tell(c.out, "# A run refuses the url of %s, which %s.\n", name, leadsHere(name))
	}
	if len(list) > endpoint.MaxModels {
		shell.Tell(c.out, "# The list has %d models. The first %d were looked at; write the entry of another by hand.\n", len(list), endpoint.MaxModels)
	}
	for _, l := range left {
		shell.Tell(c.out, "# Left out %q: %s\n", l.Name, l.Why)
	}
	shell.Tell(c.out, "# Next: write what is missing, since a key with no value is refused. The first line of a model is the name that\n"+
		"# your roles and graphs give it: you may choose another. Leave out a model that writes no text, such as one for embeddings.\n"+
		"# Then name the model in a role, such as implementer: {agent: opencode, model: %s} under roles,\n"+
		"# and check it all, in the folder of a project:\n#   %s\n", firstName(entries), shell.Line("ygg", "doctor", "--config", f.config))
	return ExitDone
}

// leadsHere says what is wrong with a url at which a person may ask and that a run refuses.
func leadsHere(name string) string {
	if _, known := schema.KnownEndpoint(name); known { // its url is not the operator's to write
		return "leads to this machine: a blocker of names can do that, so look at the resolver and the hosts file of this machine"
	}
	return "leads to this machine by another name: write localhost or 127.0.0.1 as its host"
}

// firstName is the common name of the first of entries, as it stands there.
func firstName(entries string) string {
	line := strings.Split(entries, "\n")[1] // after the line of models
	return strings.TrimSuffix(strings.TrimSpace(line), ":")
}

// named is the names of a list as a sentence has them.
func named(names []string) string {
	switch last := len(names) - 1; last {
	case -1:
		return "none"
	case 0:
		return names[0]
	default:
		return strings.Join(names[:last], ", ") + " and " + names[last]
	}
}
