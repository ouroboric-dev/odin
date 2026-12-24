package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/ouroboric-dev/gungnir/schema"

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
		c.holder = c.newHolder(f)
	}
	return c.holder
}

func (c *command) newHolder(f *schema.Factory, also ...*schema.Factory) *credentials.Holder {
	return credentials.New(f, c.env(), c.err, isTerminal(c.in), also...)
}

// trackerToken is the token of a tracker entry from the holder of the config at path. The holder is made when the
// token is asked for, so that a refusal of backlog.Resolve comes first.
func (c *command) trackerToken(path string) func(context.Context, schema.FactoryTracker) (string, bool, error) {
	return func(ctx context.Context, t schema.FactoryTracker) (string, bool, error) {
		h := c.holderFor(path)
		if h == nil {
			return "", true, fmt.Errorf("%s no longer loads", path)
		}
		return h.Tracker(ctx, t)
	}
}

// hiddenValues is every credential that a report of run id must hide: those of the config the run recorded, and of
// config when it names another. A config that cannot be read is an error, since what it names is then unknown; only a
// recorded config that is gone is passed over, for the one the operator gives in its place.
func (c *command) hiddenValues(project, id, config string) ([]string, error) {
	var paths []string
	if config != "" {
		paths = append(paths, config)
	}
	s, err := run.LoadState(run.Dir(project, id))
	switch {
	case err != nil && config == "":
		return nil, fmt.Errorf("the config of run %s is unknown, so what to hide is too; give it with --config: %w", id, err)
	case err == nil && s.ConfigPath != "" && s.ConfigPath != config:
		if _, gone := os.Stat(s.ConfigPath); config == "" || !errors.Is(gone, fs.ErrNotExist) {
			paths = append(paths, s.ConfigPath)
		}
	}
	var configs []*schema.Factory
	for _, path := range paths {
		f, err := loadFactory(path)
		if err != nil {
			return nil, fmt.Errorf("the report is not written: what to hide is unknown: %w", err)
		}
		configs = append(configs, f)
	}
	if len(configs) == 0 {
		return nil, nil
	}
	if c.holder == nil { // one holder for each process, so that no command runs twice
		c.holder = c.newHolder(configs[0], configs[1:]...)
	}
	return c.holder.Values(c.ctx)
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
