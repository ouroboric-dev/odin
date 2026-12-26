package cli

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/guardrail"
	projects "github.com/ouroboric-dev/odin/internal/project"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// projectGuardrails prints the guarded paths of the project's repositories, root first, then each checked-out leaf.
func (c *command) projectGuardrails(args []string) int {
	f, _, ok := c.parse("project guardrails", args, 0, func(fl *flag.FlagSet, f *flags) {
		fl.Lookup("project").Usage = "acts on the tree --project names (default the project the current folder is in) and on nothing outside it"
	})
	if !ok {
		return ExitRefused
	}
	dir := f.project
	if !f.set["project"] {
		var err error
		if dir, err = projects.Find("."); err != nil {
			return c.refuse(fmt.Errorf("%w; give --project", err))
		}
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return c.refuse(err)
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return c.refuse(fmt.Errorf("%s is not a project folder", dir))
	}
	leaves, err := projectLeaves(c.ctx, dir, 0)
	if err != nil {
		return c.refuse(err)
	}
	dirs := []string{dir}
	for _, l := range leaves {
		if l.Dir == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(l.Dir, ".git")); err == nil {
			dirs = append(dirs, l.Dir)
		}
	}
	code := 0
	for _, d := range dirs {
		if !c.repoGuardrails(d) {
			code = ExitFailed
		}
	}
	return code
}

// repoGuardrails prints one repository's guarded paths, the built-in entries last, and reports whether all of them are
// sound. A built-in entry matches no file in most repositories, and that is sound.
func (c *command) repoGuardrails(dir string) bool {
	g, err := schema.LoadGuardrails(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		shell.Tell(c.err, "%s: %s\n", shown(dir), shown(err.Error()))
		return false
	}
	if g == nil {
		g = &schema.Guardrails{}
	}
	out, err := git.Output(c.ctx, dir, "ls-files", "-z")
	if err != nil {
		shell.Tell(c.err, "%s: cannot list tracked files: %s\n", shown(dir), shown(err.Error()))
		return false
	}
	var tracked []string
	for _, p := range strings.Split(string(out), "\x00") {
		if p != "" {
			tracked = append(tracked, p)
		}
	}
	sound := true
	line := func(label, note string, matches func(string) bool, wanted bool) {
		n := 0
		for _, p := range tracked {
			if matches(p) {
				n++
			}
		}
		s := fmt.Sprintf("%s\t%s\t%d files\t%s", shown(dir), shown(label), n, shown(note))
		if n == 0 && wanted {
			s += "\tUNMATCHED"
			sound = false
		}
		shell.Tell(c.out, "%s\n", s)
	}
	glob := func(pattern string) func(string) bool {
		return func(p string) bool { return schema.MatchGlob(pattern, p) }
	}
	if len(g.Guarded) == 0 && len(g.Suite) == 0 {
		shell.Tell(c.out, "%s: guards nothing of its own\n", shown(dir))
	}
	for _, e := range g.Guarded {
		line(e.Path, e.Why, glob(e.Path), true)
	}
	for _, e := range g.Suite {
		line("suite "+e.Path, e.Tests, glob(e.Path), true)
	}
	for _, e := range guardrail.BuiltIn(guardrail.InLayers(tracked)) {
		line(e.Pattern, e.Why, e.Matches, false)
	}
	return sound
}
