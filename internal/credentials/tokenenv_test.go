package credentials_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/odin/internal/credentials"
)

const validRest = `roles:
  planner: { agent: scripted, model: none, options: { script: /nonexistent/script.yaml } }
  implementer: { agent: scripted, model: none, options: { script: /nonexistent/script.yaml } }
budget:
  per_run: { tokens: 100000, turns: 100 }
  per_day: { tokens: 200000, turns: 200 }
`

func tracker(project, tokenEnv string) string {
	return "  - { project: " + project + ", kind: command, command: adapter, scope: a/b, token_env: " + tokenEnv + " }\n"
}

func configOf(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "factory.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// A token_env names the variable of a secret: ygg takes it out of its own environment, so it is never one of the names
// ygg relies on. The value is not shown: the likeliest paste is a tracker's token, which looks like no secret's name.
func TestLoadRefusesATokenEnvThatDoesNotLookLikeASecret(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"PATH", "HTTPS_PROXY", "ghp_madeup1234567890abcdef", "github_pat_11MADEUP_abcdef"} {
		path := configOf(t, "trackers:\n"+tracker("acme/shop", name)+validRest)
		f, data, err := credentials.Load(path, adapters.All)
		want := path + `: trackers: project "acme/shop": token_env` +
			" does not look like the name of a secret, and is not shown, since it may be a pasted token: such a name holds TOKEN, KEY, SECRET, PASSWORD or CREDENTIAL, or ends in _PAT"
		if f != nil || data == nil || err == nil || err.Error() != want {
			t.Errorf("Load() with %s = %v, %v; want no config and %q", name, f, err, want)
		}
	}
	for _, name := range []string{"TRACKER_TOKEN", "GH_PAT", "api_key", "SHOP_SECRET", "DB_PASSWORD", "GCP_CREDENTIALS"} {
		if _, _, err := credentials.Load(configOf(t, "trackers:\n"+tracker("acme/shop", name)+validRest), adapters.All); err != nil {
			t.Errorf("Load() with %s = %v", name, err)
		}
	}
}

// The variable of an endpoint's credential is held to the same form. The name is not shown: a person may have put the
// credential itself there.
func TestLoadRefusesAnEndpointsVariableThatDoesNotLookLikeASecret(t *testing.T) {
	t.Parallel()
	body := func(name string) string {
		return "endpoints:\n  claude:\n    credential: { env: " + name + " }\n" + validRest
	}
	path := configOf(t, body("made_up_value"))
	_, _, err := credentials.Load(path, adapters.All)
	want := path + ": endpoints.claude.credential.env does not look like the name of a secret, and is not shown, since it may be a pasted token: " +
		"such a name holds TOKEN, KEY, SECRET, PASSWORD or CREDENTIAL, or ends in _PAT"
	if err == nil || err.Error() != want {
		t.Errorf("Load() = %v, want %q", err, want)
	}
	if _, _, err := credentials.Load(configOf(t, body("TEAM_CLAUDE_TOKEN")), adapters.All); err != nil {
		t.Errorf("Load() with a secret's name = %v", err)
	}
}

// What is taken out comes from the config's bytes, so a config that does not load, whose bytes a command may still use,
// takes its names out too; and a name that does not look like a secret's is taken out nowhere.
//
// serial: the test sets the package's UnsetOnLoad.
func TestTheTokenNamesOfAConfigsBytesAreTakenOut(t *testing.T) {
	var out []string
	credentials.UnsetOnLoad = func(name string) error { out = append(out, name); return nil }
	t.Cleanup(func() { credentials.UnsetOnLoad = nil })
	names := tracker("a/a", "FIRST_TOKEN") + tracker("a/b", "PATH") + tracker("a/c", "HOME") + tracker("a/d", "XDG_STATE_HOME")
	for what, c := range map[string]struct {
		body string
		want []string
	}{
		"an endpoint's variable":     {"nonsense: 1\nendpoints:\n  mine: { credential: { env: MINE_KEY } }\n" + validRest, []string{"MINE_KEY"}},
		"an endpoint's, by an alias": {"nonsense: 1\nx: &c { env: MINE_KEY }\nendpoints:\n  mine: { credential: *c }\n", []string{"MINE_KEY"}},
		"no roles":                   {"trackers:\n" + names, []string{"FIRST_TOKEN"}},
		"a key ygg does not know":    {"nonsense: 1\ntrackers:\n" + names + validRest, []string{"FIRST_TOKEN"}},
		"trackers in the wrong form": {"trackers: { a: { token_env: MAP_TOKEN } }\n", []string{"MAP_TOKEN"}},
		"a value by an alias":        {"x: &n ALIAS_TOKEN\ntrackers:\n  - { token_env: *n }\n", []string{"ALIAS_TOKEN"}},
		// QklOQVJZX1RPS0VO is BINARY_TOKEN, and dG9rZW5fZW52 is token_env.
		"a binary key":         {"nonsense: 1\ntrackers:\n  - { !!binary dG9rZW5fZW52 : KEY_TOKEN }\n", []string{"KEY_TOKEN"}},
		"a binary value":       {"nonsense: 1\ntrackers:\n  - { token_env: !!binary QklOQVJZX1RPS0VO }\n", []string{"BINARY_TOKEN"}},
		"an alias as the key":  {"nonsense: 1\nx: &k token_env\ntrackers:\n  - { *k : STAR_TOKEN }\n", []string{"STAR_TOKEN"}},
		"in a second document": {"nonsense: 1\n---\ntrackers:\n" + names, []string{"FIRST_TOKEN"}},
		"not YAML":             {"trackers: [ { token_env: LOST_TOKEN\n\t:::", nil},
		"not a mapping":        {"just words", nil},
	} {
		out = nil
		_, _, err := credentials.Load(configOf(t, c.body), adapters.All)
		if err == nil {
			t.Errorf("%s: Load() took it", what)
		}
		if !slices.Equal(out, c.want) {
			t.Errorf("%s: taken out %q, want %q", what, out, c.want)
		}
		out = nil
		if err := credentials.UnsetTokenEnvs([]byte(c.body)); err != nil || !slices.Equal(out, c.want) {
			t.Errorf("%s: UnsetTokenEnvs() = %v, taken out %q, want %q", what, err, out, c.want)
		}
	}
}

// A personal access token's variable ends in _PAT. PAT anywhere else makes no secret: PATH holds it.
func TestSecretNameTakesAPersonalAccessTokensName(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"GH_PAT", "GITLAB_PAT", "gh_pat"} {
		if !credentials.SecretName(name) {
			t.Errorf("SecretName(%q) = false", name)
		}
	}
	for _, name := range []string{"PATH", "XDG_DATA_PATH", "PATTERN", "PAT_DIR", "COMPAT"} {
		if credentials.SecretName(name) {
			t.Errorf("SecretName(%q) = true", name)
		}
	}
}
