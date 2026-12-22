package cli

import (
	"strings"
	"testing"
)

func notice(old, nw string) string {
	return `ygg: "ygg ` + old + `" is now "ygg ` + nw + `"; the old name goes in the next release` + "\n"
}

func TestOldNamesPrintTheNewName(t *testing.T) {
	t.Parallel()
	p := t.TempDir()
	cases := []struct {
		old, nw       string
		oldArgs, args []string
	}{
		{"starter", "project init", []string{"starter", "a", "b"}, []string{"project", "init", "a", "b"}},
		{"pin", "library pin", []string{"pin", "--project", p}, []string{"library", "pin", "--project", p}},
		{"deps bump", "project deps bump", []string{"deps", "bump"}, []string{"project", "deps", "bump"}},
		{"deps", "project deps", []string{"deps"}, []string{"project", "deps"}},
		{"runs rm", "run rm", []string{"runs", "rm", "nosuch", "--project", p}, []string{"run", "rm", "nosuch", "--project", p}},
		{"runs rm", "run rm", []string{"runs", "rm", "--yes", "nosuch", "--project", p}, []string{"run", "rm", "--yes", "nosuch", "--project", p}},
		{"status", "view status", []string{"status", "nosuch", "--project", p}, []string{"view", "status", "nosuch", "--project", p}},
		{"metrics", "view metrics", []string{"metrics", "nosuch", "--project", p}, []string{"view", "metrics", "nosuch", "--project", p}},
		{"board", "view board", []string{"board", "extra", "--project", p}, []string{"view", "board", "extra", "--project", p}},
		{"workspace", "dashboard workspace", []string{"workspace"}, []string{"dashboard", "workspace"}},
		{"workspace add", "dashboard workspace add", []string{"workspace", "add"}, []string{"dashboard", "workspace", "add"}},
		{"record", "run record", []string{"record", "nosuch", "--project", p}, []string{"run", "record", "nosuch", "--project", p}},
		{"report", "run report", []string{"report", "nosuch", "--project", p}, []string{"run", "report", "nosuch", "--project", p}},
		{"resume", "run resume", []string{"resume", "nosuch", "--project", p}, []string{"run", "resume", "nosuch", "--project", p}},
		{"approve", "run approve", []string{"approve", "nosuch", "g", "--project", p}, []string{"run", "approve", "nosuch", "g", "--project", p}},
		{"reject", "run reject", []string{"reject", "nosuch", "g", "--project", p}, []string{"run", "reject", "nosuch", "g", "--project", p}},
		{"retry", "run retry", []string{"retry", "nosuch", "t", "--project", p}, []string{"run", "retry", "nosuch", "t", "--project", p}},
		{"review", "run review", []string{"review", "nosuch", "g", "--project", p}, []string{"run", "review", "nosuch", "g", "--project", p}},
		{"grade", "run grade", []string{"grade", "nosuch", "--project", p}, []string{"run", "grade", "nosuch", "--project", p}},
		{"score", "run score", []string{"score", "nosuch", "--project", p}, []string{"run", "score", "nosuch", "--project", p}},
		{"dashboard", "dashboard serve", []string{"dashboard", "--port", "99999"}, []string{"dashboard", "serve", "--port", "99999"}},
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.oldArgs, " "), func(t *testing.T) {
			t.Parallel()
			code, out, errs := runYgg(tc.oldArgs...)
			ncode, nout, nerrs := runYgg(tc.args...)
			if code != ncode || out != nout {
				t.Errorf("old: exit %d out %q; new: exit %d out %q", code, out, ncode, nout)
			}
			if n := notice(tc.old, tc.nw); !strings.HasPrefix(errs, n) {
				t.Errorf("old stderr %q does not start with %q", errs, n)
			}
			if strings.Contains(nerrs, "the old name goes in the next release\n") && strings.Contains(nerrs, `" is now "`) {
				t.Errorf("the new name prints a notice: %q", nerrs)
			}
		})
	}
}

func TestNewNamesPrintNoNotice(t *testing.T) {
	t.Parallel()
	p := t.TempDir()
	for _, args := range [][]string{
		{"run", "--graph", "nosuch", "--project", p},
		{"run", "start", "--graph", "nosuch", "--project", p},
		{"bridge", "--bogus"},
		{"init", "--yes", "--bogus"},
		{"runs", "rename"},
		{"dashboard", "--help"},
		{"dashboard", "url", "--port", "99999"},
	} {
		_, _, errs := runYgg(args...)
		if strings.Contains(errs, `" is now "`) {
			t.Errorf("ygg %v: notice %q", args, errs)
		}
	}
}
