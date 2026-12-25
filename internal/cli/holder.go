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
	"strings"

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

// hiddenValues is every credential that a report of run id must hide: those of each config that the run used, and of
// config when it names another. A file with the bytes of one that the run used stands for it. What a config of a project
// named is unknown once it changed or is gone, and a recorded config that does not load names what is unknown too: an
// error. One outside every project that changed or is gone gives what it still names, and a warning; the last one that
// the run used is an error when it is gone and the operator gives none in its place. learnt is called once every config
// is taken, before any credential is asked for.
func (c *command) hiddenValues(project, id, config string, learnt func()) ([]string, error) {
	const not = "the report is not written: what to hide is unknown: "
	s, err := run.LoadState(run.Dir(project, id))
	if err != nil && config == "" {
		return nil, fmt.Errorf("the config of run %s is unknown, so what to hide is too; give it with --config: %w", id, err)
	}
	var paths, unsure, lost []string
	named := ""
	if config != "" {
		paths = append(paths, config)
		if data, err := os.ReadFile(config); err == nil { //nolint:gosec // the operator names this file
			named = fmt.Sprintf("%x", sha256.Sum256(data))
		}
	}
	switch {
	case err != nil:
		unsure = append(unsure, "its run.json cannot be read")
	case s.ConfigPath == "":
		unsure = append(unsure, "it recorded no config")
	default:
		used := append(slices.Clone(s.EarlierConfigs), run.UsedConfig{Path: s.ConfigPath, SHA256: s.ConfigSHA256})
		for i, u := range used {
			copied := named != "" && named == u.SHA256
			done, err := run.KeptUsed(u)
			if err != nil && copied {
				continue
			} else if err != nil {
				lost = append(lost, fmt.Sprintf("%s (sha256 %.12s)", u.Path, u.SHA256))
				continue
			}
			defer done()
			data, err := os.ReadFile(u.Path)
			last := i == len(used)-1
			switch {
			case errors.Is(err, fs.ErrNotExist) && copied:
			case errors.Is(err, fs.ErrNotExist) && last && config == "":
				return nil, fmt.Errorf(not+"the config run %s recorded is gone; name one with --config: %w", id, err)
			case errors.Is(err, fs.ErrNotExist):
				unsure = append(unsure, u.Path+" is gone")
			case err == nil && fmt.Sprintf("%x", sha256.Sum256(data)) != u.SHA256:
				if !copied {
					unsure = append(unsure, u.Path+" changed")
				}
				if last || c.learn(u.Path) == nil {
					paths = append(paths, u.Path)
				}
			default:
				paths = append(paths, u.Path)
			}
		}
	}
	switch len(lost) {
	case 0:
	case 1:
		return nil, fmt.Errorf(not+"%s %w; name a copy of it, as it was then, with --config", lost[0], run.ErrConfigChanged)
	default:
		return nil, fmt.Errorf(not+"%s: each %w, and --config names a copy of one only", strings.Join(lost, ", "), run.ErrConfigChanged)
	}
	for _, path := range paths {
		if err := c.learn(path); err != nil {
			return nil, fmt.Errorf(not+"%w", err)
		}
	}
	if len(unsure) > 0 {
		fmt.Fprintf(c.err, "ygg: warning: values of an earlier config of run %s may show in the report: %s\n", id, shown(strings.Join(unsure, ", ")))
	}
	learnt()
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
