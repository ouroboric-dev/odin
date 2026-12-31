// Package backlog resolves what a run of the backlog commands needs: the project's tracker block, the
// factory's entry for it, and the environment its tracker adapter gets.
package backlog

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/git"
)

// Refusal is a refusal of the operator's setup (exit 2 in the CLI). Any other error is a failure.
type Refusal struct{ Msg string }

func (r *Refusal) Error() string { return r.Msg }

func refuse(format string, args ...any) error { return &Refusal{Msg: fmt.Sprintf(format, args...)} }

// Config is what Resolve found.
type Config struct {
	Project string // the project folder, absolute and cleaned
	Tracker schema.UmbrellaTracker
	Entry   schema.FactoryTracker
	Env     []string // the adapter's environment
	Token   string   // the credential, or "" when the entry names none
	// secrets are the credential values the adapter was handed, the token and the auth: env values, for redaction.
	secrets []string
	// versions is what the adapter's describe listed; nil until it was asked.
	versions []int
}

// Resolve checks the setup and builds the config. Each refusal comes before an adapter could run. token gives the
// entry's token, as credentials.Holder.Tracker does; envValues gives the "NAME=value" lines of an auth: env entry,
// as credentials.Holder.TrackerEnv does. Both are asked for once every other check has passed.
func Resolve(ctx context.Context, projectDir, configPath string, environ []string, load func(string) (*schema.Factory, error),
	token func(context.Context, schema.FactoryTracker) (string, bool, error),
	envValues func(context.Context, schema.FactoryTracker) ([]string, error)) (*Config, error) {
	project, err := filepath.Abs(projectDir)
	if err != nil {
		return nil, err
	}
	config, err := filepath.Abs(configPath)
	if err != nil {
		return nil, err
	}
	if err := CheckOutside("the project", project, config); err != nil {
		return nil, err
	}

	u, err := schema.LoadUmbrella(project)
	if err != nil {
		return nil, &Refusal{Msg: err.Error()}
	}
	if u.Tracker == nil {
		return nil, refuse("%s has no tracker block in umbrella.yaml", project)
	}
	f, err := load(config)
	if err != nil {
		return nil, &Refusal{Msg: err.Error()}
	}
	key := MatchKey(ctx, project)
	var entry *schema.FactoryTracker
	for i := range f.Trackers {
		if f.Trackers[i].Project == key {
			entry = &f.Trackers[i]
			break
		}
	}
	if entry == nil {
		return nil, refuse("no entry of trackers in %s matches the project %s; add one such as:\n"+
			"trackers:\n  - project: %s\n    kind: command\n    command: <adapter program>\n"+
			"    scope: <board, repository or path>\n    token_env: <variable that holds the credential>", config, key, key)
	}

	c := &Config{Project: project, Tracker: *u.Tracker, Entry: *entry}
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		switch name {
		case "PATH", "HOME", "TMPDIR", "LANG", "LANGUAGE":
			c.Env = append(c.Env, kv)
		default:
			if strings.HasPrefix(name, "LC_") {
				c.Env = append(c.Env, kv)
			}
		}
	}
	// An adapter that starts containers gets the engine of this config, and never another from ygg's environment.
	if entry.Settings[gungnir.TrackerSettingRun] == gungnir.TrackerRunContainer {
		switch {
		case f.Sandbox == nil || f.Sandbox.Engine == "":
			return nil, refuse("trackers: project %q runs in a container, and the config names no sandbox.engine", entry.Project)
		case len(f.Sandbox.Mounts) > 0:
			return nil, refuse("trackers: project %q runs in a container, which does not work with sandbox.mounts yet", entry.Project)
		}
		c.Env = append(c.Env, "CONTAINER_HOST="+f.Sandbox.Engine)
	}
	value, named, err := token(ctx, *entry)
	if errors.Is(err, credentials.ErrNotSet) && entry.TokenEnv != "" {
		// A variable that is set and empty is handed to the adapter as it is.
		if _, set := lookup(environ, entry.TokenEnv); !set {
			return nil, refuse("token_env names the variable %s, which is not set", credentials.Shown(entry.TokenEnv, false))
		}
		value, err = "", nil
	}
	if err != nil {
		return nil, &Refusal{Msg: err.Error()}
	}
	if named {
		c.Token = value
		c.Env = append(c.Env, gungnir.TrackerTokenEnv+"="+value)
		if value != "" {
			c.secrets = append(c.secrets, value)
		}
	}
	if envValues != nil {
		lines, err := envValues(ctx, *entry)
		if err != nil {
			return nil, &Refusal{Msg: err.Error()}
		}
		for _, kv := range lines {
			c.Env = append(c.Env, kv)
			if _, v, ok := strings.Cut(kv, "="); ok && v != "" {
				c.secrets = append(c.secrets, v)
			}
		}
	}
	return c, nil
}

// CheckOutside refuses the config when it lies in folder, links resolved, where a run works and could change it. what says in
// the refusal what folder is. Both may be relative to the current folder.
func CheckOutside(what, folder, config string) error {
	folder, err := filepath.Abs(folder)
	if err != nil {
		return err
	}
	config, err = filepath.Abs(config)
	if err != nil {
		return err
	}
	realFolder, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return refuse("%s: %v", folder, err)
	}
	realConfig, err := filepath.EvalSymlinks(config)
	if err != nil {
		return refuse("%s: %v", config, err)
	}
	rel, err := filepath.Rel(realFolder, realConfig)
	if err != nil {
		return refuse("%s: %v", config, err)
	}
	if rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return refuse("%s: a run could change a factory.yaml inside %s %s; it must lie outside %s", config, what, folder, what)
	}
	return nil
}

// lookup finds name in KEY=VALUE strings; the last one wins, as in a process environment.
func lookup(environ []string, name string) (string, bool) {
	var value string
	var found bool
	for _, kv := range environ {
		if k, v, ok := strings.Cut(kv, "="); ok && k == name {
			value, found = v, true
		}
	}
	return value, found
}

type matchKey struct{ project string }

// WithMatchKey has every MatchKey of project under the context give key: a command that asked about the tracker entry of
// a key goes on with that entry, also when the project's origin changes meanwhile.
func WithMatchKey(ctx context.Context, project, key string) context.Context {
	if abs, err := filepath.Abs(project); err == nil {
		project = abs
	}
	return context.WithValue(ctx, matchKey{project}, key)
}

// MatchKey is the text a factory.yaml entry's project is compared with: the normalised origin remote, or
// the project's absolute, cleaned path when it has none.
func MatchKey(ctx context.Context, project string) string {
	if abs, err := filepath.Abs(project); err == nil {
		if key, ok := ctx.Value(matchKey{abs}).(string); ok {
			return key
		}
	}
	if _, err := os.Lstat(filepath.Join(project, ".git")); err == nil {
		if url, err := git.Run(ctx, project, "config", "--get", "remote.origin.url"); err == nil && strings.TrimSpace(url) != "" {
			return NormalizeRemote(strings.TrimSpace(url))
		}
	}
	abs, err := filepath.Abs(project)
	if err != nil {
		return filepath.Clean(project)
	}
	return abs
}

// NormalizeRemote turns a git remote URL into host/path: no scheme, no user, no trailing slash or .git.
func NormalizeRemote(url string) string {
	s := url
	schemed := false
	for _, p := range []string{"https://", "http://", "ssh://", "git://"} {
		if rest, ok := strings.CutPrefix(s, p); ok {
			s, schemed = rest, true
			break
		}
	}
	host, _, _ := strings.Cut(s, "/")
	if at := strings.Index(host, "@"); at >= 0 {
		s = s[at+1:]
	}
	if !schemed {
		colon, slash := strings.Index(s, ":"), strings.Index(s, "/")
		if colon >= 0 && (slash < 0 || colon < slash) {
			s = s[:colon] + "/" + s[colon+1:]
		}
	}
	for {
		t := strings.TrimSuffix(strings.TrimSuffix(s, "/"), ".git")
		if t == s {
			return s
		}
		s = t
	}
}
