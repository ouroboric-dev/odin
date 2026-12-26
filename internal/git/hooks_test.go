package git

import (
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// plain is git with no setting of Odin's, as a person runs it.
func plain(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(env(), "HOME="+t.TempDir())
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// hooksByEvent says whether the installed git has the switch that hooksOff sets. An older one takes no hook from its config.
func hooksByEvent(t *testing.T) bool {
	t.Helper()
	out, err := plain(t, t.TempDir(), "-c", "hook.x.event=pre-commit", "-c", "hook.x.command=true", "hook", "list", "pre-commit")
	return err == nil && strings.Contains(out, "x")
}

// everyHook is a config with a hook for every event of hookEvents, each of which adds its name to the file marker.
func everyHook(marker string) string {
	var b strings.Builder
	for _, e := range hookEvents {
		b.WriteString("[hook \"on " + e + "\"]\n\tevent = " + e + "\n\tenabled = true\n\tcommand = echo " + e + " >>" + marker + "; true\n[hook \"" + e + "\"]\n\tenabled = true\n")
	}
	return b.String()
}

func appendTo(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

func ran(t *testing.T, marker string) string {
	t.Helper()
	b, err := os.ReadFile(marker)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return strings.Join(strings.Fields(string(b)), " ")
}

// No hook runs, whichever config sets it, in a command of Run, of a Repo, of Pipe or of a Foreign.
func TestNoHookOfAConfigRuns(t *testing.T) {
	for name, set := range map[string]func(t *testing.T, dir, home, config string){
		"the operator's own": func(t *testing.T, _, home, config string) { appendTo(t, filepath.Join(home, ".gitconfig"), config) },
		"the environment": func(t *testing.T, _, _, config string) {
			file := filepath.Join(t.TempDir(), "config")
			appendTo(t, file, config)
			t.Setenv("GIT_CONFIG_GLOBAL", file)
			t.Setenv("GIT_CONFIG_SYSTEM", file)
			t.Setenv("GIT_CONFIG_COUNT", "1")
			t.Setenv("GIT_CONFIG_KEY_0", "include.path")
			t.Setenv("GIT_CONFIG_VALUE_0", file)
		},
		"the repository": func(t *testing.T, dir, _, config string) { appendTo(t, filepath.Join(dir, ".git", "config"), config) },
		"an included file": func(t *testing.T, dir, _, config string) {
			appendTo(t, filepath.Join(dir, ".git", "more"), config)
			appendTo(t, filepath.Join(dir, ".git", "config"), "[include]\n\tpath = more\n")
		},
		"a file included for the folder": func(t *testing.T, dir, _, config string) {
			appendTo(t, filepath.Join(dir, ".git", "more"), config)
			appendTo(t, filepath.Join(dir, ".git", "config"), "[includeIf \"gitdir:**\"]\n\tpath = more\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir, home, marker := repo(t), t.TempDir(), filepath.Join(t.TempDir(), "ran")
			t.Setenv("HOME", home)
			set(t, dir, home, everyHook(marker))
			use(t, dir, Repo{GitDir: filepath.Join(dir, ".git"), WorkTree: dir})
			if got := ran(t, marker); got != "" {
				t.Errorf("hooks ran: %s", got)
			}
		})
	}
	t.Run("a linked working tree", func(t *testing.T) {
		dir, marker := repo(t), filepath.Join(t.TempDir(), "ran")
		linked := filepath.Join(t.TempDir(), "linked")
		for _, args := range [][]string{{"config", "extensions.worktreeConfig", "true"}, {"worktree", "add", "-q", linked}} {
			if _, err := Run(ctx, dir, args...); err != nil {
				t.Fatal(err)
			}
		}
		gitDir := filepath.Join(dir, ".git", "worktrees", "linked")
		appendTo(t, filepath.Join(gitDir, "config.worktree"), everyHook(marker))
		use(t, linked, Repo{GitDir: gitDir, WorkTree: linked})
		if got := ran(t, marker); got != "" {
			t.Errorf("hooks ran: %s", got)
		}
	})
	t.Run("a submodule", func(t *testing.T) { // a git that git starts
		sub, dir, marker := repo(t), repo(t), filepath.Join(t.TempDir(), "ran")
		for _, args := range [][]string{{"submodule", "add", "-q", sub, "sub"}, {"commit", "-q", "-m", "sub"}} {
			if _, err := Run(ctx, dir, args...); err != nil {
				t.Fatal(err)
			}
		}
		appendTo(t, filepath.Join(dir, ".git", "modules", "sub", "config"), everyHook(marker))
		if _, err := Run(ctx, filepath.Join(dir, "sub"), "commit", "-q", "--allow-empty", "-m", "ahead"); err != nil {
			t.Fatal(err)
		}
		if _, err := Run(ctx, dir, "submodule", "update", "-q", "--init"); err != nil {
			t.Fatal(err)
		}
		if got := ran(t, marker); got != "" {
			t.Errorf("hooks ran: %s", got)
		}
	})
}

// use runs commands that have hooks: a commit, a checkout, a merge, a rebase, an update of a ref, and a push.
func use(t *testing.T, dir string, r Repo) {
	t.Helper()
	remote := filepath.Join(t.TempDir(), "remote.git")
	if _, err := Run(ctx, dir, "clone", "-q", "--bare", dir, remote); err != nil {
		t.Fatal(err)
	}
	main, err := Run(ctx, dir, "branch", "--show-current")
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"checkout", "-q", "-b", "other"}, {"commit", "-q", "--allow-empty", "-m", "one"}, {"commit", "-q", "--amend", "--allow-empty", "-m", "two"},
		{"checkout", "-q", main}, {"commit", "-q", "--allow-empty", "-m", "three"}, {"merge", "-q", "-m", "merge", "other"},
		{"rebase", "-q", "--no-ff", "HEAD~1"}, {"update-ref", "refs/x/y", "HEAD"}, {"push", "-q", remote, "HEAD:refs/heads/new"}} {
		if _, err := Run(ctx, dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.Run(ctx, "update-ref", "refs/x/z", "HEAD"); err != nil {
		t.Fatal(err)
	}
	if err := r.PipeIn(ctx, strings.NewReader("create refs/x/w HEAD\n"), func(out io.Reader) error { _, err := io.ReadAll(out); return err }, "update-ref", "--stdin"); err != nil {
		t.Fatal(err)
	}
	if _, err := ForeignOutput(ctx, dir, "update-ref", "refs/x/v", "HEAD"); err != nil {
		t.Fatal(err)
	}
}

// Each event is off by its own setting: git would run a hook of the event without it.
func TestEachEventIsOff(t *testing.T) {
	dir, marker := repo(t), filepath.Join(t.TempDir(), "ran")
	appendTo(t, filepath.Join(dir, ".git", "config"), everyHook(marker))
	bites := hooksByEvent(t)
	for _, e := range hookEvents {
		if _, err := plain(t, dir, "hook", "run", "--ignore-missing", e); bites && (err != nil || ran(t, marker) != e) {
			t.Fatalf("the hook of %s does not run in a plain git (%v, %q), so this test shows nothing", e, err, ran(t, marker))
		}
		_ = os.Remove(marker)
		if out, err := Run(ctx, dir, "hook", "run", "--ignore-missing", e); err != nil || ran(t, marker) != "" {
			t.Errorf("%s: ran %q, %q, %v", e, ran(t, marker), out, err)
		}
		_ = os.Remove(marker)
	}
}

// The list is what the installed git documents. A git with an event that the list lacks fails this test: add the event.
func TestTheListOfHooksIsGits(t *testing.T) {
	var doc string
	var title *regexp.Regexp
	for _, try := range []struct{ where, file, title string }{
		{"--man-path", "man5/githooks.5.gz", `(?m)^\.SS "?([^"\n]+?)"?$`}, {"--man-path", "man5/githooks.5", `(?m)^\.SS "?([^"\n]+?)"?$`},
		{"--html-path", "githooks.adoc", `(?m)^([a-z0-9-]+)\n~~+$`}, {"--html-path", "githooks.txt", `(?m)^([a-z0-9-]+)\n~~+$`},
	} {
		at, err := plain(t, t.TempDir(), try.where)
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(filepath.Join(strings.TrimSpace(at), try.file))
		if err != nil {
			continue
		}
		defer f.Close()
		var from io.Reader = f
		if strings.HasSuffix(try.file, ".gz") {
			if from, err = gzip.NewReader(f); err != nil {
				t.Fatal(err)
			}
		}
		b, err := io.ReadAll(from)
		if err != nil {
			t.Fatal(err)
		}
		doc, title = string(b), regexp.MustCompile(try.title)
		break
	}
	if doc == "" {
		t.Skip("the documentation of git is not installed here, so its list of hooks is not known. Nothing else notices a new event of git: run this test where the documentation is")
	}
	var theirs []string
	for _, m := range title.FindAllStringSubmatch(doc, -1) {
		theirs = append(theirs, strings.ReplaceAll(m[1], `\-`, "-"))
	}
	slices.Sort(theirs)
	if len(theirs) < 20 {
		t.Fatalf("the documentation of git names only %q", theirs)
	}
	for _, e := range theirs {
		if !slices.Contains(hookEvents, e) {
			t.Errorf("git has the hook %s, and hookEvents does not", e)
		}
	}
}

// A git that takes hooks from its config and cannot switch them off by event is not run.
func TestAGitThatCannotSwitchHooksOffIsRefused(t *testing.T) {
	for name, c := range map[string]struct {
		said    string
		refused bool
	}{
		"2.39":               {"git version 2.39.5", false},
		"2.53":               {"git version 2.53.1", false},
		"2.54":               {"git version 2.54.0", true},
		"2.54 of Apple":      {"git version 2.54.3 (Apple Git-160)", true},
		"2.54 with no patch": {"git version 2.54", true},
		"2.54 custom":        {"git version 2.54-custom", true},
		"2.54 rc":            {"git version 2.54rc0", true},
		"2.54 with a v":      {"git version v2.54.0", true},
		"2.54 with zeros":    {"git version 2.054.0", true},
		"2.54 after a line":  {"wrapper: starting git\ngit version 2.54.1", true},
		"2.55":               {"git version 2.55.0", false},
		"2.56":               {"git version 2.56.1", false},
		"2.5":                {"git version 2.5.4", false},
		"2.540":              {"git version 2.540.0", false},
		"3.0":                {"git version 3.0.0", false},
		"3.2.54":             {"git version 3.2.54", false},
		"12.54":              {"git version 12.54.0", false},
		"no number":          {"git version unknown", false},
		"nothing":            {"", false},
	} {
		t.Run(name, func(t *testing.T) {
			version, refused := c.said, c.refused
			bin, marker := t.TempDir(), filepath.Join(t.TempDir(), "ran")
			write(t, filepath.Join(bin, "git"), "#!/bin/sh\ncase \"$*\" in version) echo '"+version+"';; *) echo ran >>"+marker+";; esac\n")
			t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
			dir := t.TempDir()
			_, errRun := Run(ctx, dir, "status")
			errPipe := Repo{GitDir: dir, WorkTree: dir}.Pipe(ctx, func(io.Reader) error { return nil }, "status")
			for _, err := range []error{errRun, errPipe} {
				if refused != (err != nil) || refused && !strings.Contains(err.Error(), "2.55") {
					t.Errorf("git %s gives %v", version, err)
				}
			}
			if (ran(t, marker) == "") != refused {
				t.Errorf("git %s ran: %q", version, ran(t, marker))
			}
		})
	}
}

// A git that was refused is asked again, since a person updates it while a dashboard runs. One that passed is not.
func TestARefusalIsNotKept(t *testing.T) {
	bin, asked := t.TempDir(), filepath.Join(t.TempDir(), "asked")
	says := func(version string) {
		t.Helper()
		write(t, filepath.Join(bin, "git"), "#!/bin/sh\ncase \"$*\" in version) echo asked >>"+asked+"; echo git version "+version+";; esac\n")
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	for _, c := range []struct {
		version string
		refused bool
		asked   string // how often until now
	}{{"2.54.0", true, "asked"}, {"2.54.0", true, "asked asked"}, {"2.55.0", false, "asked asked asked"}, {"2.55.0", false, "asked asked asked"}} {
		says(c.version)
		if _, err := Run(ctx, bin, "status"); (err != nil) != c.refused {
			t.Errorf("git %s gives %v", c.version, err)
		}
		if got := ran(t, asked); got != c.asked {
			t.Errorf("git %s: %q, want %q", c.version, got, c.asked)
		}
	}
}
