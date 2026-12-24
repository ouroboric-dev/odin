package cli

import (
	"os"

	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/run"
)

// holderFor is the holder of this process's credentials, made at its first use from the config at path. It is nil
// for a config that does not load: the run that is given none refuses that config in its own words.
func (c *command) holderFor(path string) *credentials.Holder {
	if c.holder == nil {
		f, err := loadFactory(path)
		if err != nil {
			return nil
		}
		environ := os.Environ
		if c.environ != nil {
			environ = c.environ
		}
		c.holder = credentials.New(f, environ(), c.err, isTerminal(c.in))
	}
	return c.holder
}

// holderOfRun is holderFor the config that run id of project records; nil when there is no such run to read.
func (c *command) holderOfRun(project, id string) *credentials.Holder {
	if !run.ValidID(id) {
		return nil
	}
	s, err := run.LoadState(run.Dir(project, id))
	if err != nil {
		return nil
	}
	return c.holderFor(s.ConfigPath)
}

// closeCredentials stops any credential's command that still runs.
func (c *command) closeCredentials() {
	if c.holder != nil {
		c.holder.Close()
	}
}
