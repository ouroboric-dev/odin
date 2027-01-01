package cli

import (
	"cmp"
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
	"github.com/ouroboric-dev/odin/internal/shell"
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
	return credentials.New(f, c.env(), cmp.Or(c.rawErr, c.err), isTerminal(c.in), credentials.Unsetting(c.unset))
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

// load is loadFactory, or loadOldFactory for a command that starts nothing.
func (c *command) load(path string) (*schema.Factory, error) {
	if c.old {
		return loadOldFactory(path)
	}
	return loadFactory(path)
}

// learn loads the config at path, once for each process, and has the holder take it. A command of several configs
// learns them all before it asks for a credential of any, so that no credential's command is handed a variable that
// another of them names for a token.
func (c *command) learn(path string) error {
	if c.learnt[path] != nil {
		return nil
	}
	f, err := c.load(path)
	if err != nil {
		return err
	}
	if c.holder == nil {
		c.holder = c.newHolder(f)
	} else if err := c.holder.Add(f); err != nil {
		return err
	}
	if c.learnt == nil {
		c.learnt = map[string]*schema.Factory{}
	}
	c.learnt[path] = f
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

// trackerEnvValues is the auth: env values of a tracker entry from the holder of the config at path, as trackerToken
// is for the token. The holder is made when the values are asked for, so that a refusal of backlog.Resolve comes first.
func (c *command) trackerEnvValues(path string) func(context.Context, schema.FactoryTracker) ([]string, error) {
	return func(ctx context.Context, t schema.FactoryTracker) ([]string, error) {
		h, err := c.holderFor(path)
		if err != nil {
			return nil, err
		}
		if h == nil {
			return nil, fmt.Errorf("%s no longer loads", path)
		}
		return h.TrackerEnv(ctx, t)
	}
}

// hiddenValues is every credential that a report of run id must hide: those of each config that the run used, and of
// config when it names another. A file with the bytes of one that the run used stands for it. The current one is an error
// when what it names is unknown: it does not load, a command of it fails, it lies in a project and changed or is gone, or
// it is gone and the operator gives none in its place. An earlier one like that is a warning. One outside every project
// that changed gives what it names now; an earlier one in a project does not, since a session may have written it.
// A run from before endpoints is an error too, whatever its config is now.
// learnt is called once every config is taken, before any credential is asked for.
func (c *command) hiddenValues(project, id, config string, learnt func()) ([]string, error) {
	const not = "the report is not written: what to hide is unknown: "
	s, err := run.LoadState(run.Dir(project, id))
	// The run itself says that it is from before endpoints: by now the config can be a new one.
	switch {
	case err != nil:
		return nil, fmt.Errorf(not+"whether the run is from before endpoints is unknown: %w", err)
	case !s.SinceEndpoints:
		way := "The ygg from before endpoints can still write it"
		if s.Steps != nil { // which that one never wrote
			way = "This ygg has taken the run up since, so the one from before endpoints cannot read it either"
		}
		return nil, fmt.Errorf(not+"run %s is from before endpoints, and its records can hold credentials that only a config of that time named, which this ygg cannot ask for. %s", id, way)
	}
	var must, may, unsure []string // the configs that have to give their values, those that need not, and what is missing
	named := ""
	if config != "" {
		must = append(must, config)
		if data, err := os.ReadFile(config); err == nil { //nolint:gosec // the operator names this file
			named = fmt.Sprintf("%x", sha256.Sum256(data))
		}
	}
	if s.ConfigPath == "" {
		unsure = append(unsure, "it recorded no config")
	} else {
		used := append(slices.Clone(s.EarlierConfigs), run.UsedConfig{Path: s.ConfigPath, SHA256: s.ConfigSHA256})
		for i, u := range used {
			current, copied := i == len(used)-1, named != "" && named == u.SHA256
			name := fmt.Sprintf("its earlier config %s (sha256 %.12s)", u.Path, u.SHA256)
			if current {
				name = "its current config " + u.Path
			}
			done, err := run.KeptUsed(u)
			switch {
			case err != nil && copied:
				continue
			case err != nil && current:
				return nil, fmt.Errorf(not+"%w; put it back, or name a copy of it, as it was then, with --config", err)
			case err != nil:
				unsure = append(unsure, name+" changed or is gone")
				continue
			}
			defer done()
			data, err := os.ReadFile(u.Path)
			switch {
			case errors.Is(err, fs.ErrNotExist) && copied:
				continue
			case errors.Is(err, fs.ErrNotExist) && current && config == "":
				return nil, fmt.Errorf(not+"the config run %s recorded is gone; name one with --config: %w", id, err)
			case errors.Is(err, fs.ErrNotExist):
				unsure = append(unsure, name+" is gone")
				continue
			case err == nil && !copied && fmt.Sprintf("%x", sha256.Sum256(data)) != u.SHA256:
				unsure = append(unsure, name+" changed")
			}
			if current {
				must = append(must, u.Path)
			} else {
				may = append(may, u.Path)
			}
		}
	}
	for _, path := range must {
		if err := c.learn(path); err != nil {
			_, oldErr := loadOldFactory(path)
			if address := (credentials.AddressError{}); oldErr == nil && !errors.As(err, &address) {
				return nil, fmt.Errorf(not+"%s is from before endpoints, and this ygg cannot ask for the credentials that it names", path)
			}
			return nil, fmt.Errorf(not+"%w", err)
		}
	}
	earlier := map[*schema.Factory]string{}
	for _, path := range may {
		if slices.Contains(must, path) {
			continue
		}
		if err := c.learn(path); err != nil {
			unsure = append(unsure, "its earlier config "+path+" does not load")
			continue
		}
		earlier[c.learnt[path]] = path
	}
	learnt()
	var values []string
	if c.holder != nil {
		values, err = c.holder.ValuesBut(c.ctx, func(f *schema.Factory, err error) bool {
			path, ok := earlier[f]
			if ok {
				unsure = append(unsure, fmt.Sprintf("its earlier config %s: %v", path, err))
			}
			return ok
		})
		if err != nil {
			return nil, err
		}
	}
	if len(unsure) > 0 {
		shell.Tell(c.err, "ygg: warning: values of a config that run %s used may show in the report: %s; --config <copy> adds one, as it was then\n", id, shown(strings.Join(unsure, ", ")))
	}
	return values, nil
}

// closeCredentials stops any credential's command that still runs.
func (c *command) closeCredentials() {
	if c.holder != nil {
		c.holder.Close()
	}
}
