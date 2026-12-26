package engine

import (
	"context"
	"maps"

	"github.com/ouroboric-dev/gungnir"
)

// DesignEnv names to a command in a leaf's sandbox the sha256 of the run's design input or, without one, of the leaf's
// own design/ at the commit that its branch starts from, as the run records it (run.State.DesignHash, spec §4.1): the
// design-copy check of a UI leaf compares its design/ with it (spec §9.5). It comes from run.json, never from the leaf as
// a session left it, so nothing that a session does there can change what the check compares with.
const DesignEnv = "YGG_DESIGN_SHA256"

// designRunner is a sandbox's runner that gives every command the design hash.
type designRunner struct {
	runner gungnir.Runner
	sha256 string
}

func (d designRunner) Run(ctx context.Context, c gungnir.Cmd) (gungnir.ExecResult, error) {
	env := maps.Clone(c.Env)
	if env == nil {
		env = map[string]string{}
	}
	env[DesignEnv] = d.sha256
	c.Env = env
	return d.runner.Run(ctx, c)
}

// envRunner gives every command it runs variables of its own, besides the command's.
type envRunner struct {
	runner gungnir.Runner
	env    map[string]string
}

func (e envRunner) Run(ctx context.Context, c gungnir.Cmd) (gungnir.ExecResult, error) {
	env := maps.Clone(c.Env)
	if env == nil {
		env = map[string]string{}
	}
	maps.Copy(env, e.env)
	c.Env = env
	return e.runner.Run(ctx, c)
}
