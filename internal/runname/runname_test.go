package runname

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHeading(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"# A title\nbody":        "A title",
		"intro\n###### Six  \n":  "Six",
		"body\n\n## Second\r\n":  "Second",
		"first line\nnot a head": "",
		"####### seven\n":        "",
		"#nospace\n":             "",
		"":                       "",
		"text\n# One\n## Two":    "One",
	}
	for in, want := range cases {
		if got := Heading(in); got != want {
			t.Errorf("Heading(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHeadingOfFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := filepath.Join(dir, "b.md")
	if err := os.WriteFile(p, []byte("# From file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := HeadingOfFile(p); got != "From file" {
		t.Errorf("got %q", got)
	}
	link := filepath.Join(dir, "l.md")
	if err := os.Symlink(p, link); err != nil {
		t.Fatal(err)
	}
	if got := HeadingOfFile(link); got != "" {
		t.Errorf("symlink gave %q", got)
	}
	if got := HeadingOfFile(dir); got != "" {
		t.Errorf("dir gave %q", got)
	}
	if got := HeadingOfFile(filepath.Join(dir, "none")); got != "" {
		t.Errorf("missing gave %q", got)
	}
	big := filepath.Join(dir, "big.md")
	if err := os.WriteFile(big, []byte(strings.Repeat("x", 70<<10)+"\n# Late\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := HeadingOfFile(big); got != "" {
		t.Errorf("heading past 64 KiB gave %q", got)
	}
}

func TestReference(t *testing.T) {
	t.Parallel()
	const pat = `^Change request from backlog item (B-[0-9]+)`
	if got := Reference(pat, "Change request from backlog item B-499: x"); got != "B-499" {
		t.Errorf("got %q", got)
	}
	for _, c := range [][2]string{
		{pat, "other"}, {"", "x"}, {pat, ""}, {`(`, "x"}, {`x`, "x"}, {`(a)(b)`, "ab"},
	} {
		if got := Reference(c[0], c[1]); got != "" {
			t.Errorf("Reference(%q,%q) = %q", c[0], c[1], got)
		}
	}
}

func TestValid(t *testing.T) {
	t.Parallel()
	bad := []string{
		"", "a/b", `a\b`, "~home", "C:x", "c:", "a\nb", "a\x00b", "a\u202eb", "a b",
		strings.Repeat("x", 81), "hello bob now", "BOB", "bob.smith",
	}
	for _, s := range bad {
		if Valid(s, "bob") {
			t.Errorf("Valid(%q) = true", s)
		}
	}
	for _, s := range []string{"B-499 fix", "bobby", "1:x", strings.Repeat("é", 80), "x ~ y"} {
		if !Valid(s, "bob") {
			t.Errorf("Valid(%q) = false", s)
		}
	}
	if Valid("a b", "a") || !Valid("cat bat", "a") {
		t.Error("user a must hide only the word a")
	}
	if !Valid("anything", "") {
		t.Error("empty user matches nothing")
	}
}

func TestShownOrder(t *testing.T) {
	t.Parallel()
	const u = "bob"
	cases := []struct {
		name string
		in   Inputs
		want string
	}{
		{"rename wins", Inputs{"mine", "B-1", "t", "h"}, "mine"},
		{"bad rename skipped", Inputs{"a/b", "B-1", "t", "h"}, "B-1 t"},
		{"title alone", Inputs{"", "", "t", "h"}, "t"},
		{"reference alone never", Inputs{"", "B-1", "", "h"}, "h"},
		{"reference alone no heading", Inputs{Reference: "B-1"}, ""},
		{"path in title", Inputs{"", "B-1", "../x/y", "h"}, "h"},
		{"bad reference", Inputs{"", "B\n1", "t", "h"}, "h"},
		{"join too long dropped", Inputs{"", "B-1", strings.Repeat("x", 78), "h"}, "h"},
		{"user in title", Inputs{"", "B-1", "bob did it", "h"}, "h"},
		{"bad heading", Inputs{"", "", "", "x\u202ey"}, ""},
		{"heading", Inputs{Heading: "h"}, "h"},
		{"nothing", Inputs{}, ""},
	}
	for _, c := range cases {
		if got := Shown(c.in, u); got != c.want {
			t.Errorf("%s: Shown = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestFallback(t *testing.T) {
	t.Parallel()
	if got := Fallback("20261221-052337-3f676d", "g"); got != "2026-12-21 g" {
		t.Errorf("got %q", got)
	}
	if got := Fallback("junk", "g"); got != "g" {
		t.Errorf("got %q", got)
	}
}
