package cli

import (
	"bytes"
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func runYgg(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Main(context.Background(), args, &out, &errb)
	return code, out.String(), errb.String()
}

// ygg --help prints the ten groups, in order, and no bridge.
func TestHelpShowsTheTenGroups(t *testing.T) {
	t.Parallel()
	for _, a := range []string{"--help", "-h", "help"} {
		code, out, _ := runYgg(a)
		if code != 0 {
			t.Fatalf("ygg %s: exit %d", a, code)
		}
		var seen []string
		for _, m := range regexp.MustCompile(`(?m)^  ygg (\S+)`).FindAllStringSubmatch(out, -1) {
			if len(seen) == 0 || seen[len(seen)-1] != m[1] {
				seen = append(seen, m[1])
			}
		}
		want := "init doctor project library run view graph dashboard models sandbox"
		if got := strings.Join(seen, " "); got != want {
			t.Errorf("ygg %s: groups %q, want %q", a, got, want)
		}
		if strings.Contains(out, "bridge") {
			t.Errorf("ygg %s mentions bridge", a)
		}
	}
	if code, out, errs := runYgg(); code != 2 || out != "" || !strings.HasPrefix(errs, "usage:") {
		t.Errorf("no args: exit %d, out %q", code, out)
	}
}

func TestGroupHelpListsSubcommands(t *testing.T) {
	t.Parallel()
	cases := map[string][]string{
		"project":   {"init", "sync", "deps bump", "guardrails", "nothing outside it", "compose.yaml"},
		"run":       {"start", "resume", "rm", "clean", "report"},
		"view":      {"status", "metrics", "board"},
		"library":   {"pin"},
		"dashboard": {"serve", "url", "rotate-key", "workspace", "not the work folder"},
		"models":    {"preset", "(advanced)", "advanced"},
	}
	for g, wants := range cases {
		code, out, _ := runYgg(g, "--help")
		if code != 0 {
			t.Errorf("ygg %s --help: exit %d", g, code)
		}
		for _, w := range wants {
			if !strings.Contains(out, w) {
				t.Errorf("ygg %s --help lacks %q:\n%s", g, w, out)
			}
		}
	}
}

func TestGroupUnknownSubcommandIsRefused(t *testing.T) {
	t.Parallel()
	for _, g := range []string{"run", "view", "project", "library", "dashboard"} {
		code, out, errs := runYgg(g, "nope")
		if code != 2 || out != "" || !strings.Contains(errs, "ygg "+g+`: unknown subcommand "nope"`) || !strings.Contains(errs, "  ygg "+g) {
			t.Errorf("ygg %s nope: exit %d, stderr %q", g, code, errs)
		}
	}
}

// The new forms reach what the old names reach: same stdout, exit code and stderr
// once the command's own name is set aside. Each pair gets real arguments.
// serial: t.Setenv points HOME and the XDG folders at temp folders, which t.Parallel forbids.
func TestNewFormsDoWhatTheOldNamesDo(t *testing.T) {
	proj := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	p := "--project=" + proj
	pairs := [][2][]string{
		{{"run", "resume", "r-1", p}, {"resume", "r-1", p}},
		{{"run", "approve", "r-1", "gate", p}, {"approve", "r-1", "gate", p}},
		{{"run", "reject", "r-1", "gate", "--reason", "no", p}, {"reject", "r-1", "gate", "--reason", "no", p}},
		{{"run", "retry", "r-1", "task", p}, {"retry", "r-1", "task", p}},
		{{"run", "review", "r-1", "gate", "--export", "x.html", p}, {"review", "r-1", "gate", "--export", "x.html", p}},
		{{"run", "grade", "r-1", p}, {"grade", "r-1", p}},
		{{"run", "score", "r-1", "--score", "5", "--well", "a", "--wrong", "b", p}, {"score", "r-1", "--score", "5", "--well", "a", "--wrong", "b", p}},
		{{"run", "record", "r-1", p}, {"record", "r-1", p}},
		{{"run", "report", "r-1", p}, {"report", "r-1", p}},
		{{"run", "start", "--graph", "nope", p}, {"run", "--graph", "nope", p}},
		{{"run", "--graph", "nope", p}, {"run", "--graph", "nope", p}},
		{{"run", "rm", "r-1", "--dry-run", "--no-containers", p}, {"runs", "rm", "r-1", "--dry-run", "--no-containers", p}},
		{{"run", "rm", "--level", "bad", p}, {"runs", "rm", "--level", "bad", p}},
		{{"view", "status", "r-1", p}, {"status", "r-1", p}},
		{{"view", "metrics", "r-1", "--json", p}, {"metrics", "r-1", "--json", p}},
		{{"view", "board", p}, {"board", p}},
		{{"library", "pin", "lib", p}, {"pin", "lib", p}},
		{{"project", "deps", "bump", "pkg", "v1", "--canary", "leaf", p}, {"deps", "bump", "pkg", "v1", "--canary", "leaf", p}},
		{{"project", "init", "--dry-run", filepath.Join(proj, "u")}, {"starter", "--dry-run", filepath.Join(proj, "u")}},
		{{"dashboard", "workspace", "list"}, {"workspace", "list"}},
		{{"dashboard", "workspace", "remove", "nope"}, {"workspace", "remove", "nope"}},
		{{"dashboard", "workspace", "reindex", "nope"}, {"workspace", "reindex", "nope"}},
		{{"dashboard", "url", "--port", "bad"}, {"dashboard", "url", "--port", "bad"}},
		{{"dashboard", "rotate-key", "--port", "bad"}, {"dashboard", "rotate-key", "--port", "bad"}},
		{{"dashboard", "serve", "--port", "bad"}, {"dashboard", "--port", "bad"}},
	}
	norm := func(s string, args []string) string {
		return strings.NewReplacer("ygg dashboard serve", "ygg X", "ygg project init", "ygg X", "ygg "+strings.Join(args[:2], " "), "ygg X", "ygg "+args[0], "ygg X", "ygg starter", "ygg X").Replace(s)
	}
	for _, c := range pairs {
		c1, o1, e1 := runYgg(c[0]...)
		c2, o2, e2 := runYgg(c[1]...)
		if _, rest, ok := strings.Cut(e2, "the old name goes in the next release\n"); ok { // the notice is TestOldNamesPrintTheNewName's
			e2 = rest
		}
		if c1 != c2 || o1 != o2 || norm(e1, c[0]) != norm(e2, c[1]) {
			t.Errorf("%v: exit %d out %q err %q; old %v: exit %d out %q err %q", c[0], c1, o1, e1, c[1], c2, o2, e2)
		}
	}
	if code, _, errs := runYgg("run", "--graph", "x", "--project", proj); code != 2 || strings.Contains(errs, "unknown subcommand") {
		t.Errorf("bare run: exit %d, %q", code, errs)
	}
}

func TestInitHelpDoesNotSayStarter(t *testing.T) {
	t.Parallel()
	_, out, errs := runYgg("init", "--help")
	all := out + errs
	if strings.Contains(strings.ToLower(all), "starter") || !strings.Contains(all, "sets up this machine") || !strings.Contains(all, "-yes") {
		t.Errorf("init help: %q", all)
	}
}

// TestGroupCommandsNameTheirNewNames: the messages of the grouped commands name the new names, never the old ones.
func TestGroupCommandsNameTheirNewNames(t *testing.T) {
	t.Parallel()
	old := regexp.MustCompile(`\bygg (metrics|pin|workspace)\b`)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"view", "metrics"}, "ygg view metrics"},
		{[]string{"library", "pin"}, "ygg library pin"},
		{[]string{"dashboard", "workspace", "nosuch"}, "ygg dashboard workspace"},
	} {
		code, _, errs := runYgg(tc.args...)
		if code == 0 {
			t.Errorf("%v: exit 0, want a refusal", tc.args)
		}
		if !strings.Contains(errs, tc.want) {
			t.Errorf("%v: stderr %q lacks %q", tc.args, errs, tc.want)
		}
		if m := old.FindString(errs); m != "" {
			t.Errorf("%v: stderr %q holds the old name %q", tc.args, errs, m)
		}
	}
}
