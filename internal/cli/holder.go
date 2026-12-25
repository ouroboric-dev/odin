package cli

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/run"
)

// takeCredentials keeps the environment ygg was started with for what reads a credential, and takes the credential
// variables out of the process's own, before any program starts. A config's token_env variables follow as each config
// loads (Main sets credentials.UnsetOnLoad).
func (c *command) takeCredentials(unset func(string) error) error {
	environ := c.env()
	c.environ = func() []string { return slices.Clone(environ) }
	c.unset = unset
	for _, name := range credentials.Variables() {
		if err := unset(name); err != nil {
			return fmt.Errorf("taking %s out of the environment: %w", name, err)
		}
	}
	return nil
}

// sub is a command that runs inside c, with its output on out: it reads credentials from where c does.
func (c *command) sub(ctx context.Context, out io.Writer) *command {
	return &command{ctx: ctx, in: c.in, out: out, err: out, host: c.host, environ: c.environ, unset: c.unset}
}

// newHolder is the holder of this process, made of f, which is nil for a command that reads no config.
func (c *command) newHolder(f *schema.Factory) *credentials.Holder {
	return credentials.New(f, c.env(), c.err, isTerminal(c.in), credentials.Unsetting(c.unset))
}

// holderFor is the one holder of this process's credentials, which has taken the config at path too. It is made at
// the first config that loads, and is nil while none has: the run that is given none refuses that config in its own
// words. The error is the holder's refusal of a config that comes too late (credentials.ErrAddedLate).
func (c *command) holderFor(path string) (*credentials.Holder, error) {
	if err := c.learn(path); errors.Is(err, credentials.ErrAddedLate) {
		return nil, err
	}
	return c.holder, nil
}

// learn loads the config at path, once for each process, and has the holder take it. A command of several configs
// learns them all before it asks for a credential of any, so that no credential's command is handed a variable that
// another of them names for a token.
func (c *command) learn(path string) error {
	if c.learnt[path] {
		return nil
	}
	f, err := loadFactory(path)
	if err != nil {
		return err
	}
	if c.holder == nil {
		c.holder = c.newHolder(f)
	} else if err := c.holder.Add(f); err != nil {
		return err
	}
	if c.learnt == nil {
		c.learnt = map[string]bool{}
	}
	c.learnt[path] = true
	return nil
}

// trackerToken is the token of a tracker entry from the holder of the config at path. The holder is made when the
// token is asked for, so that a refusal of backlog.Resolve comes first.
func (c *command) trackerToken(path string) func(context.Context, schema.FactoryTracker) (string, bool, error) {
	return func(ctx context.Context, t schema.FactoryTracker) (string, bool, error) {
		h, err := c.holderFor(path)
		if err != nil {
			return "", true, err
		}
		if h == nil {
			return "", true, fmt.Errorf("%s no longer loads", path)
		}
		return h.Tracker(ctx, t)
	}
}

// hiddenValues is every credential that a report of run id must hide: those of the config the run recorded, and of
// config when it names another. A config that cannot be read is an error, since what it names is then unknown; only a
// recorded config that is gone is passed over, for the one the operator gives in its place, and one inside a project
// only for an unchanged copy.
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
		switch _, serr := os.Stat(s.ConfigPath); {
		case !errors.Is(serr, fs.ErrNotExist):
			paths = append(paths, s.ConfigPath)
		case config == "":
			return nil, fmt.Errorf("the report is not written: what to hide is unknown: the config run %s recorded is gone; "+
				"name one with --config: %w", id, serr)
		}
	}
	if err == nil {
		done, kerr := run.KeptConfig(s)
		if kerr != nil {
			// A copy of the file as the run recorded it names all that the run's own config would hide; no other file does.
			if data, rerr := os.ReadFile(config); rerr != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != s.ConfigSHA256 { //nolint:gosec // the operator names this file
				return nil, fmt.Errorf("the report is not written: what to hide is unknown: %w; put it back, or name an unchanged copy with --config", kerr)
			}
			paths = []string{config}
		} else {
			defer done()
		}
	}
	for _, path := range paths {
		if err := c.learn(path); err != nil {
			return nil, fmt.Errorf("the report is not written: what to hide is unknown: %w", err)
		}
	}
	if c.holder == nil {
		return nil, nil
	}
	return c.holder.Values(c.ctx)
}

// closeCredentials stops any credential's command that still runs.
func (c *command) closeCredentials() {
	if c.holder != nil {
		c.holder.Close()
	}
}
