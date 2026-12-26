package shell

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/programtest"
)

// The test binary is the command that the shells start: it prints its arguments, each with a NUL after it.
func TestMain(m *testing.M) {
	if os.Getenv("SHELL_TEST_ARGS") != "" {
		for _, a := range os.Args[1:] {
			fmt.Print(a + "\x00")
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

var words = []string{
	"/srv/slotbook", "a b", "a  b", "it's", "'", "''", "'a'", `a\b`, `\`, `\\`, `a\'b`, `'\''`, `a\nb`, `end\`, "", `"`, "$HOME", "`id`", "$(id)",
	"!!", "a!b", "it's!b", `a\!b`, "=ls", "%self", "%1", "~", "~root", "--o=~/x", "--output=/a b/c", "*", "?", "[a]", "{a,b}", "a;b", "a&b", "a|b", "<file>", "#a",
	"^a^b", "é", "日本", "-", "--", "a=b", "@a", "+1", ":(top,literal)a b", "(a)",
}

// Each shell gives the command exactly the words.
func TestEveryShellReadsTheSameWords(t *testing.T) {
	t.Parallel()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	line := Line(append([]string{program}, words...)...)
	if strings.Contains(line, "\n") || !Copyable(line) {
		t.Fatalf("the line does not show as it is: %q", line)
	}
	for name, args := range map[string][]string{
		"sh":                              {"-c", line},
		"dash":                            {"-c", line},
		"bash":                            {"--norc", "--noprofile", "-c", line},
		"bash with history":               nil,
		"zsh":                             {"-f", "-c", line},
		"zsh with its options for quotes": {"-f", "-o", "rc_quotes", "-o", "magic_equal_subst", "-c", line},
		"fish":                            {"--no-config", "-c", line},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			shell := strings.Fields(name)[0]
			bin, err := exec.LookPath(shell)
			if err != nil {
				t.Skipf("%s is not installed", shell)
			}
			cmd := exec.Command(bin, args...)
			if name == "bash with history" {
				cmd = exec.Command(bin, "--norc", "--noprofile")
				cmd.Stdin = strings.NewReader("set -o history\nset -H\ntrue before\n" + line + "\n")
			}
			cmd.Dir = t.TempDir()
			cmd.Env = []string{"SHELL_TEST_ARGS=1", "HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8"}
			out, err := cmd.CombinedOutput()
			got := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
			if err != nil || !slices.Equal(got, words) {
				t.Errorf("%v, the command got\n%q, want\n%q", err, got, words)
			}
		})
	}
}

func TestAPlainWordStaysAsItIs(t *testing.T) {
	t.Parallel()
	const want = "ygg run rm 20261201-090000-a1b2c3 --project /srv/slot-book_1.x"
	if got := Line("ygg", "run", "rm", "20261201-090000-a1b2c3", "--project", "/srv/slot-book_1.x"); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

var unseen = []string{"a\nb", "a\x1b[2Jb", "a\u202eb", "a\u200bb", "a\u00a0b", "a\u2028b", "a\xffb", "a\tb", "a\x7fb"}

// A word with a character that does not show stands in no command: the text says what to do by hand.
func TestNoLineForAWordThatDoesNotShow(t *testing.T) {
	t.Parallel()
	for _, w := range unseen {
		got := Line("podman", "rm", "-f", w)
		if strings.Contains(got, "podman rm") || !strings.Contains(got, "by hand") || !Copyable(got) {
			t.Errorf("%q: %s", w, got)
		}
		if got := LineOr("remove it by hand", "rm", "-r", w); got != "remove it by hand" {
			t.Errorf("%q: %s", w, got)
		}
	}
	if got := LineOr("remove it by hand", "rm", "-r", "a b"); got != "rm -r 'a b'" {
		t.Errorf("got %s", got)
	}
}

// The phrase that stands where a command would is no command: a person who gives it to a shell starts nothing.
func TestNoShellRunsThePhrase(t *testing.T) {
	t.Parallel()
	bin := t.TempDir()
	for _, name := range []string{"by", "hand", "hand:", "a", "command", "since", "ygg", "ygg,", "podman", "podman,", "with", "started"} {
		programtest.Write(t, bin+"/"+name, "#!/bin/sh\n: >\"$STARTED\"\n")
	}
	const tail = "; started; $(started) `started` & started | started > file ' ; started ' \\' ; started #"
	for _, w := range append([]string{"a\n" + tail, "a\nstarted\n", "a\x1b) ; started ; (a", "a\x1b'" + tail}, unseen...) {
		for _, line := range []string{Line("podman", "rm", "-f", w), Line("ygg", "run", "clean", "--project", w, "--config", "a b; started"), Line(w)} {
			if strings.Contains(line, "\n") || !Copyable(line) || !strings.Contains(line, "by hand") {
				t.Errorf("%q does not show, or does not say what to do", line)
			}
			for name, args := range map[string][]string{
				"sh": nil, "dash": nil, "bash": {"--norc", "--noprofile"}, "zsh": {"-f"}, "fish": {"--no-config"},
			} {
				shell, err := exec.LookPath(name)
				if err != nil {
					continue // TestEveryShellReadsTheSameWords says which are not installed
				}
				for how, cmd := range map[string]*exec.Cmd{
					"an argument": exec.Command(shell, append(slices.Clone(args), "-c", line)...),
					"its input":   exec.Command(shell, args...),
				} {
					dir := t.TempDir()
					cmd.Dir = dir
					cmd.Env = []string{"STARTED=" + dir + "/started", "HOME=" + dir + "/home", "PATH=" + bin + ":" + os.Getenv("PATH"), "LANG=C.UTF-8"}
					if how == "its input" {
						cmd.Stdin = strings.NewReader(line + "\n")
					}
					out, _ := cmd.CombinedOutput() // it is an error, or nothing
					left, err := os.ReadDir(dir)
					if err != nil {
						t.Fatal(err)
					}
					for _, f := range left {
						if f.Name() != "home" {
							t.Errorf("%s, as %s, made %s of %q:\n%s", name, how, f.Name(), line, out)
						}
					}
				}
			}
		}
	}
}

// Shown changes no command in a text, whatever else stands there.
func TestShownKeepsACommand(t *testing.T) {
	t.Parallel()
	line := Line(append([]string{"podman"}, words...)...)
	for _, w := range unseen {
		got := Shown(w + " is left: " + line + "\n" + w)
		if !strings.Contains(got, " is left: "+line) || !Copyable(got) {
			t.Errorf("%q: %s", w, got)
		}
	}
	if got := Shown("a\nb\x1b é"); got != `a\nb\x1b é` {
		t.Errorf("got %s", got)
	}
}

// A value of several lines stays below the line that it is on, and the format's own line breaks stay.
func TestTell(t *testing.T) {
	t.Parallel()
	two := "one\nygg: two\x1b[2K"
	for _, c := range []struct {
		format string
		args   []any
		want   string
	}{
		{"ygg: %v\nnext\n", []any{errors.New(two)}, "ygg: one\n  ygg: two\x1b[2K\nnext\n"},
		{"%s|%d|%*d|%.3s|%v\n", []any{two, 3, 4, 5, two, nil}, "one\n  ygg: two\x1b[2K|3|   5|one|<nil>\n"},
		{"%q\n", []any{"a\nb"}, "\"a\\nb\"\n"},
		{"%s\n", []any{"one\n\ntwo\n"}, "one\n\n  two\n"},
		{"%s\n", []any{"one\r\ntwo\r\n"}, "one\n  two\n"},
		{"- run: %s\n", []any{Line("ygg", "run", "--project", "/work/a b's \"c\"")}, "- run: " + Line("ygg", "run", "--project", "/work/a b's \"c\"") + "\n"},
		{"%s\n%s", []any{"a", Own("the run\nygg run resume\n")}, "a\nthe run\nygg run resume\n"},
	} {
		var b strings.Builder
		Tell(&b, c.format, c.args...)
		if b.String() != c.want {
			t.Errorf("%q: got %q, want %q", c.format, b.String(), c.want)
		}
	}
}

// What a Screen passes on shows, whatever is written to it and in whatever pieces: a terminal acts on no part of it.
func TestScreen(t *testing.T) {
	t.Parallel()
	in := "é\ta\nb\x1b[2K\r\n\r\x00\x7f\u0085\u009b\u2028\u202e\xff 😀\u00a0."
	want := "é\ta\nb\\x1b[2K\\r\n\\r\\x00\\u007f\\u0085\\u009b\\u2028\\u202e\\xff 😀\u00a0."
	for size := 1; size <= len(in); size++ {
		var b strings.Builder
		s := NewScreen(&b)
		for rest := in; rest != ""; {
			n := min(size, len(rest))
			if got, err := s.Write([]byte(rest[:n])); got != n || err != nil {
				t.Fatalf("wrote %d, %v", got, err)
			}
			rest = rest[n:]
		}
		if b.String() != want {
			t.Errorf("in pieces of %d: got %q, want %q", size, b.String(), want)
		}
	}
	var b strings.Builder
	s := NewScreen(&b)
	_, _ = s.Write([]byte("cut \xf0\x9f"))
	s.Flush()
	if b.String() != `cut \xf0\x9f` {
		t.Errorf("got %q", b.String())
	}
	// JSON stays the same value.
	v := "a\x7f\u009b\u2028\x1b"
	j, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	b.Reset()
	_, _ = NewScreen(&b).Write(j)
	var back string
	if err := json.Unmarshal([]byte(b.String()), &back); err != nil || back != v {
		t.Errorf("%s is %q, %v", b.String(), back, err)
	}
}

// A log keeps its lines, and loses its colours and its other control characters.
func TestLog(t *testing.T) {
	t.Parallel()
	if got := Log("\x1b[1;31mred\x1b[0m\tx\r\n50%\r100%\n\x1b]0;title\x07end\x1b\x00"); got != "red\tx\n50%\n100%\nend" {
		t.Errorf("got %q", got)
	}
}
