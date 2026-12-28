package delivery

import (
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

const (
	runBranch = "ygg/r1"
	shop      = "shop.go"
	till      = "till.go"
)

// goFile is a file with functions of one shape, so a line can stand in the wrong one, and far enough apart that work in
// one is no conflict with work in another. A name's line follows it.
func goFile(lines map[string]string) string {
	var b strings.Builder
	b.WriteString("package shop\n")
	for _, f := range []string{"Open", "Sell", "Close", "Count"} {
		fmt.Fprintf(&b, "\nfunc %s() {\n\tbegin()\n\tcheck()\n%s\tcheck()\n\tend()\n}\n", f, lines[f])
	}
	return b.String()
}

// forge is an operator's repository, with the repository of the reviewers in the same folder: its branch trunk is what
// origin's default branch will be, and its branch review is origin's branch of the run. fetched makes them the
// remote-tracking ones. The operator's own main stays at the base.
type forge struct {
	*testing.T
	dir, base, landed string
	gone              bool // origin no longer has the branch of the run
}

func (f *forge) git(args ...string) string {
	f.Helper()
	return treetest.Git(f, f.dir, args...)
}

func (f *forge) put(file, body string) {
	f.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, file), []byte(body), 0o644); err != nil {
		f.Fatal(err)
	}
}

// commit writes body to file on the current branch and commits all there is.
func (f *forge) commit(file, body string) string {
	f.Helper()
	f.put(file, body)
	return f.commitAll("change " + file)
}

// mode lets file run as a program.
func (f *forge) mode(file string) {
	f.Helper()
	if err := os.Chmod(filepath.Join(f.dir, file), 0o755); err != nil {
		f.Fatal(err)
	}
}

func (f *forge) commitAll(message string) string {
	f.Helper()
	f.git("add", "-A")
	f.git("commit", "-q", "--allow-empty", "-m", message)
	return f.git("rev-parse", "HEAD")
}

// one is a part of one commit, a line in Sell; three is a part of three, in two files and a new one.
func one(t *testing.T) *forge {
	return delivered(t, func(f *forge) { f.commit(shop, goFile(map[string]string{"Sell": "\tpay()\n"})) })
}

func three(t *testing.T) *forge {
	return delivered(t, func(f *forge) {
		f.commit(shop, goFile(map[string]string{"Sell": "\tpay()\n"}))
		f.commit(till, goFile(map[string]string{"Open": "\tcash()\n"}))
		f.commit("price.go", "package shop\n\nconst price = 3\n")
	})
}

func delivered(t *testing.T, part func(f *forge)) *forge {
	t.Helper()
	f := &forge{T: t, dir: t.TempDir()}
	f.git("init", "-q", "-b", "main")
	f.put(shop, goFile(nil))
	f.put(till, goFile(nil))
	f.put("logo.bin", "\x00\x01logo")
	f.base = f.commitAll("the base")
	f.git("checkout", "-q", "-b", "review")
	part(f)
	f.landed = f.git("rev-parse", "HEAD")
	f.git("checkout", "-q", "-b", "trunk", f.base)
	return f
}

// fetched is what a git fetch of the operator gives, and the operator's working tree on their main again.
func (f *forge) fetched() {
	f.git("checkout", "-q", "main")
	f.git("remote", "add", "origin", "https://forge.example/shop.git")
	f.git("update-ref", "refs/remotes/origin/main", "trunk")
	f.git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	if !f.gone {
		f.git("update-ref", "refs/remotes/origin/"+runBranch, "review")
	}
	f.git("branch", "-q", "-D", "trunk", "review")
}

func (f *forge) find() Merge {
	f.Helper()
	m, err := FindMerge(f.Context(), filepath.Join(f.dir, ".git"), f.base, f.landed, runBranch)
	if err != nil {
		f.Fatal(err)
	}
	return m
}

// The ways a reviewer merges. Each leaves trunk checked out, and returns its head.

func (f *forge) merge() string {
	f.Helper()
	f.git("merge", "-q", "--no-ff", "-m", "merge", "review")
	return f.git("rev-parse", "HEAD")
}

// squash is a squash of review, with more done to the files before its commit.
func (f *forge) squash(more ...func()) string {
	f.Helper()
	f.git("merge", "-q", "--squash", "review")
	for _, do := range more {
		do()
	}
	return f.commitAll("squash")
}

// rebase puts each commit of review on trunk, with more done to the first of them.
func (f *forge) rebase(more ...func()) string {
	f.Helper()
	for i, c := range strings.Fields(f.git("rev-list", "--topo-order", "--reverse", "--no-merges", "trunk..review")) {
		f.git("cherry-pick", c)
		if i == 0 && len(more) > 0 {
			more[0]()
			f.git("add", "-A")
			f.git("commit", "-q", "--amend", "--no-edit")
		} else {
			f.git("commit", "-q", "--amend", "--no-edit", "--date=2001-02-03T04:05:06Z") // a forge rewrites each one
		}
	}
	return f.git("rev-parse", "HEAD")
}

// update is the button "Update branch": trunk merged into review.
func (f *forge) update() {
	f.Helper()
	f.git("checkout", "-q", "review")
	f.git("merge", "-q", "--no-ff", "-m", "update branch", "trunk")
	f.git("checkout", "-q", "trunk")
}

// onReview is a commit that a reviewer adds to the branch of the run.
func (f *forge) onReview(file, body string) string {
	f.Helper()
	f.git("checkout", "-q", "review")
	c := f.commit(file, body)
	f.git("checkout", "-q", "trunk")
	return c
}

func (f *forge) elsewhere() string { return f.commit("other.txt", "other work\n") }

// close by: two lines from the part's line in Sell, which is after the first check().
func (f *forge) closeBy() string {
	return f.commit(shop, strings.Replace(goFile(nil), "func Sell() {\n\tbegin()\n", "func Sell() {\n\tbegin(1)\n", 1))
}

func (f *forge) want(got Merge, want Merge) {
	f.Helper()
	if got.Commit != want.Commit {
		f.Errorf("the merge is %q, want %q\n%s", got.Commit, want.Commit, f.git("log", "--all", "--graph", "--oneline", "--stat"))
	}
	for _, l := range []struct {
		what      string
		got, want []string
	}{{"Altered", got.Altered, want.Altered}, {"Ask", got.Ask, want.Ask}, {"Warn", got.Warn, want.Warn}} {
		if !slices.Equal(l.got, l.want) {
			f.Errorf("%s = %q, want %q\n%s", l.what, l.got, l.want, f.git("log", "--all", "--graph", "--oneline", "--stat"))
		}
	}
	if asks := len(want.Altered)+len(want.Ask) > 0; asks != (got.Diff != "") {
		f.Errorf("the diff command is %q, and commits to look at: %v", got.Diff, asks)
	}
}

func TestFindTheMerge(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		part  func(*testing.T) *forge
		merge func(f *forge) string
	}{
		"a merge commit":                       {three, (*forge).merge},
		"a squash":                             {three, func(f *forge) string { return f.squash() }},
		"a rebase of three commits":            {three, func(f *forge) string { return f.rebase() }},
		"a fast-forward":                       {three, func(f *forge) string { f.git("merge", "-q", "--ff-only", "review"); return f.landed }},
		"a merge after Update branch":          {three, func(f *forge) string { f.update(); return f.merge() }},
		"a squash after Update branch":         {three, func(f *forge) string { f.update(); return f.squash() }},
		"a squash near other work":             {three, func(f *forge) string { f.closeBy(); return f.squash() }},
		"a rebase near other work":             {three, func(f *forge) string { f.closeBy(); return f.rebase() }},
		"one commit, squashed":                 {one, func(f *forge) string { return f.squash() }},
		"one commit, merged":                   {one, (*forge).merge},
		"one commit, squashed after an update": {one, func(f *forge) string { f.update(); return f.squash() }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := c.part(t)
			f.elsewhere()
			if name == "a fast-forward" { // it needs a default branch that did not move
				f.git("reset", "-q", "--hard", f.base)
			}
			want := c.merge(f)
			f.fetched()
			f.want(f.find(), Merge{Commit: want})
		})
	}
	t.Run("in a repository with no remote", func(t *testing.T) {
		t.Parallel()
		f := three(t)
		f.elsewhere()
		want := f.squash()
		f.git("checkout", "-q", "main")
		f.git("reset", "-q", "--hard", "trunk")
		f.want(f.find(), Merge{Commit: want})
	})
	t.Run("a local main that is ahead is not read", func(t *testing.T) {
		t.Parallel()
		f := one(t)
		f.fetched()
		f.git("merge", "-q", "--ff-only", f.landed)
		f.want(f.find(), Merge{})
	})
	t.Run("in a shallow clone", func(t *testing.T) {
		t.Parallel()
		f := three(t)
		f.elsewhere()
		want := f.squash()
		f.fetched()
		if err := os.WriteFile(filepath.Join(f.dir, ".git", "shallow"), []byte(f.base+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.want(f.find(), Merge{Commit: want})
	})
}

func TestAnAlteredChangeIsNoMerge(t *testing.T) {
	t.Parallel()
	price := "price.go"
	for name, c := range map[string]struct {
		part func(*testing.T) *forge
		// do merges the part altered, and returns the commits that the gate must list, and a text that the diff must show
		do func(f *forge) (altered []string, shows string)
	}{
		"a merge with a further commit": {three, func(f *forge) ([]string, string) {
			f.onReview(price, "package shop\n\nconst price = 4\n")
			return []string{f.merge()}, "const price = 4"
		}},
		"a merge with a further commit elsewhere": {three, func(f *forge) ([]string, string) {
			f.onReview("extra.go", "package shop // extra\n")
			return []string{f.merge()}, "// extra"
		}},
		"a squash with one file more": {three, func(f *forge) ([]string, string) {
			return []string{f.squash(func() { f.put("extra.go", "package shop // extra\n") })}, "// extra"
		}},
		"a squash with another indentation": {three, func(f *forge) ([]string, string) {
			return []string{f.squash(func() { f.put(shop, goFile(map[string]string{"Sell": "\t\tpay()\n"})) })}, "\t\tpay()"
		}},
		"a squash with another file mode": {three, func(f *forge) ([]string, string) {
			return []string{f.squash(func() { f.mode(price) })}, "new mode 100755"
		}},
		"a squash with another binary file": {three, func(f *forge) ([]string, string) {
			return []string{f.squash(func() { f.put("logo.bin", "\x00\x01logO") })}, "logo.bin"
		}},
		"a squash with the same line in another function": {one, func(f *forge) ([]string, string) {
			return []string{f.squash(func() { f.put(shop, goFile(map[string]string{"Close": "\tpay()\n"})) })}, "pay()"
		}},
		"a rebase with one commit edited": {three, func(f *forge) ([]string, string) {
			head := f.rebase(func() { f.put(shop, goFile(map[string]string{"Sell": "\tpay(2)\n"})) })
			return []string{f.git("rev-parse", head+"~2"), f.git("rev-parse", head+"~1"), head}, "pay(2)"
		}},
		"a rebase with a file added to its first commit": {three, func(f *forge) ([]string, string) {
			head := f.rebase(func() { f.put("extra.go", "package shop // extra\n") })
			return []string{f.git("rev-parse", head+"~2"), f.git("rev-parse", head+"~1"), head}, "// extra"
		}},
		"a squash with one file more, then an empty commit": {three, func(f *forge) ([]string, string) {
			c := f.squash(func() { f.put("extra.go", "package shop // extra\n") })
			f.commitAll("empty")
			return []string{c}, "// extra"
		}},
		"one commit, a squash with one file more, then an empty commit": {one, func(f *forge) ([]string, string) {
			c := f.squash(func() { f.put("extra.go", "package shop // extra\n") })
			f.commitAll("empty")
			return []string{c}, "// extra"
		}},
		"one commit, a squash with one file more, then the file changed again": {one, func(f *forge) ([]string, string) {
			c := f.squash(func() { f.put("extra.go", "package shop // extra\n") })
			f.commit("extra.go", "package shop // extra again\n")
			return []string{c}, "// extra"
		}},
		"one commit, put in as two halves with a line more in the first": {func(t *testing.T) *forge {
			return delivered(t, func(f *forge) {
				f.commit(shop, goFile(map[string]string{"Open": "\tcash()\n", "Sell": "\tpay()\n"}))
			})
		}, func(f *forge) ([]string, string) {
			first := f.commit(shop, goFile(map[string]string{"Open": "\tcash()\n", "Count": "\textra()\n"}))
			return []string{first, f.commit(shop, goFile(map[string]string{"Open": "\tcash()\n", "Sell": "\tpay()\n", "Count": "\textra()\n"}))}, "extra()"
		}},
		"a conflict in a merge, one side taken whole": {one, func(f *forge) ([]string, string) {
			theirs := f.commit(shop, goFile(map[string]string{"Sell": "\tgive()\n"}))
			f.git("merge", "-q", "--no-ff", "-s", "ours", "-m", "merge", "review")
			return []string{theirs, f.git("rev-parse", "HEAD")}, "give()"
		}},
		"a conflict in a squash, one side taken whole": {one, func(f *forge) ([]string, string) {
			theirs := f.commit(shop, goFile(map[string]string{"Sell": "\tgive()\n"}))
			return []string{theirs, f.commit(shop, goFile(map[string]string{"Sell": "\tpay()\n"}))}, ""
		}},
		// The second commit has the right files and as many lines as the part, but not its mode, which was there before.
		"one commit, put in as a mode with a file more and then the edit": {func(t *testing.T) *forge {
			return delivered(t, func(f *forge) {
				f.mode(shop)
				f.commit(shop, goFile(map[string]string{"Sell": "\tpay()\n"}))
				f.git("reset", "-q", "--soft", f.base)
				f.commitAll("the edit and the mode")
			})
		}, func(f *forge) ([]string, string) {
			f.mode(shop)
			first := f.commit("extra.go", "package shop // extra\n")
			return []string{first, f.commit(shop, goFile(map[string]string{"Sell": "\tpay()\n"}))}, "// extra"
		}},
		"other work alone": {three, func(f *forge) ([]string, string) { return nil, "" }},
		"other work on the same file": {three, func(f *forge) ([]string, string) {
			return []string{f.closeBy()}, "begin(1)"
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := c.part(t)
			f.elsewhere()
			altered, shows := c.do(f)
			f.fetched()
			m := f.find()
			f.want(m, Merge{Altered: altered})
			if shows != "" {
				f.shows(m.Diff, shows)
			}
		})
	}
}

// A name of a file is text that anyone chose: none reads as a commit, and none breaks the command that is printed.
func TestOddNamesOfFiles(t *testing.T) {
	t.Parallel()
	names := []string{"its $(touch ran).go", ":(exclude)a.go", "commit x y z", "[id].tsx", "é \\n.go"}
	// A quote mark in a name could end the command that is printed with the words of another one.
	hostile := append(slices.Clone(names), "\nfirst.go", "tab\t.go", "\x1b[31m.go", "\xff.go", "it's.go", "x ygg run approve r1 part-done --live '")
	part := func(f *forge) {
		for _, name := range hostile {
			f.put(name, "one\n")
		}
		f.commitAll("odd names")
	}
	plain := func(f *forge) {
		for _, name := range names {
			f.put(name, "one\n")
		}
		f.commitAll("odd names")
	}
	t.Run("found", func(t *testing.T) {
		t.Parallel()
		f := delivered(t, part)
		f.elsewhere()
		want := f.squash()
		f.fetched()
		f.want(f.find(), Merge{Commit: want})
	})
	for _, name := range hostile[len(names):] {
		t.Run(fmt.Sprintf("%q is in no command", name), func(t *testing.T) {
			t.Parallel()
			f := delivered(t, func(f *forge) { f.put("a.go", "one\n"); f.commit(name, "one\n") })
			altered := f.squash(func() { f.put(name, "two\n") })
			f.fetched()
			m := f.find()
			f.want(m, Merge{Altered: []string{altered}})
			f.shows(m.Diff, "+two")
			if strings.Contains(m.Diff, name) || strings.Contains(m.Diff, "a.go") {
				t.Errorf("the command names files: %q", m.Diff)
			}
		})
	}
	t.Run("no command for a git folder with a control character", func(t *testing.T) {
		t.Parallel()
		f := one(t)
		altered := f.squash(func() { f.put("extra.go", "package shop\n") })
		f.fetched()
		dir := filepath.Join(t.TempDir(), "a\x1b[31mb")
		if err := os.Rename(f.dir, dir); err != nil {
			t.Fatal(err)
		}
		f.dir = dir
		if m := f.find(); !slices.Equal(m.Altered, []string{altered}) || m.Diff != "" {
			t.Errorf("Altered %q, Diff %q; want %s and no command", m.Altered, m.Diff, altered)
		}
	})
	t.Run("altered", func(t *testing.T) {
		t.Parallel()
		f := delivered(t, plain)
		f.elsewhere()
		altered := f.squash(func() { f.put(names[1], "two\n"); f.put(names[0], "three\n") })
		f.fetched()
		m := f.find()
		f.want(m, Merge{Altered: []string{altered}})
		f.shows(m.Diff, "+two")
		f.shows(m.Diff, "+three")
		for _, name := range names {
			if !strings.Contains(m.Diff, "':(top,literal)"+strings.ReplaceAll(name, `\`, `'\\'`)+"'") {
				t.Errorf("the command does not name %q: %s", name, m.Diff)
			}
		}
	})
	t.Run("many files, and the command names none", func(t *testing.T) {
		t.Parallel()
		f := delivered(t, func(f *forge) {
			for i := range maxDiffFiles + 1 {
				f.put(fmt.Sprintf("f%d.go", i), "one\n")
			}
			f.commitAll("many files")
		})
		altered := f.squash(func() { f.put("f3.go", "two\n") })
		f.fetched()
		m := f.find()
		f.want(m, Merge{Altered: []string{altered}})
		f.shows(m.Diff, "+two")
		if strings.Contains(m.Diff, "f3.go") {
			t.Errorf("the command names %d files: %s", maxDiffFiles+1, m.Diff)
		}
	})
}

// A squash into a file that the default branch renamed has other files than the part, so it is not taken for the merge. The
// gate must show it all the same. A rebase of several commits is found there, commit by commit.
func TestAMergeAfterARename(t *testing.T) {
	t.Parallel()
	renamed := func(f *forge) string {
		f.git("mv", shop, "store.go")
		return f.commitAll("rename")
	}
	t.Run("a squash is listed", func(t *testing.T) {
		t.Parallel()
		f := three(t)
		rename := renamed(f)
		f.elsewhere()
		c := f.squash()
		f.elsewhere() // empty: the file is there
		f.fetched()
		m := f.find()
		f.want(m, Merge{Altered: []string{rename, c}})
		f.shows(m.Diff, "store.go")
	})
	t.Run("a squash of one commit, whose file is all it changes, is listed", func(t *testing.T) {
		t.Parallel()
		f := one(t)
		rename := renamed(f)
		c := f.squash()
		f.commit("more.txt", "more\n")
		f.fetched()
		f.want(f.find(), Merge{Altered: []string{rename, c}})
	})
	t.Run("a rebase is found", func(t *testing.T) {
		t.Parallel()
		f := delivered(t, func(f *forge) {
			f.commit(shop, goFile(map[string]string{"Sell": "\tpay()\n"}))
			f.commit(shop, goFile(map[string]string{"Sell": "\tpay()\n", "Open": "\tcash()\n"}))
		})
		renamed(f)
		want := f.rebase()
		f.fetched()
		f.want(f.find(), Merge{Commit: want})
	})
}

// undone is a part of commits of which the first and the last undo each other: a file, or a line beside the part's own.
// Between them, one commit does what the whole part does, or two do.
func undone(steps int) func(*testing.T) *forge {
	return func(t *testing.T) *forge {
		return delivered(t, func(f *forge) {
			f.commit("tmp", "notes\n")
			f.commit(shop, goFile(map[string]string{"Sell": "\tpay()\n"}))
			if steps == 2 {
				f.commit(till, goFile(map[string]string{"Open": "\tcash()\n"}))
			}
			f.git("rm", "-q", "tmp")
			f.commitAll("remove tmp")
		})
	}
}

func undoneLine(steps int) func(*testing.T) *forge {
	return func(t *testing.T) *forge {
		return delivered(t, func(f *forge) {
			f.commit(shop, goFile(map[string]string{"Open": "\tdebug()\n"}))
			f.commit(shop, goFile(map[string]string{"Open": "\tdebug()\n", "Sell": "\tpay()\n"}))
			if steps == 2 {
				f.commit(till, goFile(map[string]string{"Open": "\tcash()\n"}))
			}
			f.commit(shop, goFile(map[string]string{"Sell": "\tpay()\n"}))
		})
	}
}

const extra = "package shop // extra\n"

func (f *forge) extra() { f.put("extra.go", extra) }

// A commit of such a rebase can change what the whole part does, and it is no squash: the search goes on to the last one,
// and what a reviewer changed on the way is asked about.
func TestAPartWhoseCommitsUndoEachOther(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		part func(int) func(*testing.T) *forge
		// listed is the order in which the gate lists the commits of an altered rebase of three, counted from its last
		listed []string
	}{"a file": {undone, []string{"~1", "~2", ""}}, "a line": {undoneLine, []string{"~2", "~1", ""}}} {
		altered := func(f *forge) Merge {
			var m Merge
			for _, back := range c.listed {
				m.Altered = append(m.Altered, f.git("rev-parse", "refs/remotes/origin/main"+back))
			}
			return m
		}
		t.Run(name+", a rebase", func(t *testing.T) {
			t.Parallel()
			f := c.part(1)(t)
			f.elsewhere()
			want := f.rebase()
			f.fetched()
			f.want(f.find(), Merge{Commit: want})
		})
		t.Run(name+", a rebase with a file added to its first commit", func(t *testing.T) {
			t.Parallel()
			f := c.part(1)(t)
			f.elsewhere()
			f.rebase(f.extra)
			f.fetched()
			m := f.find()
			f.want(m, altered(f))
			f.shows(m.Diff, "// extra")
		})
		t.Run(name+", a rebase with a file added to its first commit, and two joined", func(t *testing.T) {
			t.Parallel()
			f := c.part(2)(t)
			f.elsewhere()
			steps := strings.Fields(f.git("rev-list", "--reverse", f.base+".."+f.landed))
			f.git("cherry-pick", steps[0])
			f.extra()
			f.git("add", "-A")
			f.git("commit", "-q", "--amend", "--no-edit")
			f.git("cherry-pick", "--no-commit", steps[1], steps[2])
			f.commitAll("two in one")
			f.git("cherry-pick", steps[3])
			f.fetched()
			m := f.find()
			f.want(m, altered(f))
			f.shows(m.Diff, "// extra")
		})
		t.Run(name+", a rebase with a further commit", func(t *testing.T) {
			t.Parallel()
			f := c.part(1)(t)
			f.elsewhere()
			added := f.onReview("extra.go", extra)
			head := f.rebase()
			f.fetched()
			m := f.find()
			f.want(m, Merge{Commit: f.git("rev-parse", head+"~1"), Ask: []string{added}})
			f.shows(m.Diff, "// extra")
		})
		for how, merge := range map[string]func(*forge) string{"a merge commit": (*forge).merge, "a squash": func(f *forge) string { return f.squash() }} {
			t.Run(name+", "+how, func(t *testing.T) {
				t.Parallel()
				f := c.part(1)(t)
				f.elsewhere()
				want := merge(f)
				f.fetched()
				f.want(f.find(), Merge{Commit: want})
			})
		}
	}
	// The other work could be the first commit of a rebase, altered.
	t.Run("a squash after other work on a file that two commits change is asked about", func(t *testing.T) {
		t.Parallel()
		f := undoneLine(1)(t)
		other := f.closeBy()
		c := f.squash()
		f.fetched()
		f.want(f.find(), Merge{Altered: []string{other, c}})
	})
	// Its merge commit has the right files and lines, and holds the line and the file that came before it.
	t.Run("a step that went in with a merge commit of its own, after an altered one", func(t *testing.T) {
		t.Parallel()
		f := undoneLine(1)(t)
		steps := strings.Fields(f.git("rev-list", "--reverse", f.base+".."+f.landed))
		f.git("cherry-pick", "--no-commit", steps[0])
		f.extra()
		first := f.commitAll("the first step and more")
		f.git("checkout", "-q", "-b", "side")
		f.git("cherry-pick", steps[1])
		f.git("checkout", "-q", "trunk")
		f.git("merge", "-q", "--no-ff", "-m", "merge the second step", "side")
		second := f.git("rev-parse", "HEAD")
		f.git("cherry-pick", steps[2])
		third := f.git("rev-parse", "HEAD")
		f.fetched()
		m := f.find()
		f.want(m, Merge{Altered: []string{first, second, third}})
		f.shows(m.Diff, "// extra")
	})
	t.Run("a merge commit after other work on such a file", func(t *testing.T) {
		t.Parallel()
		f := undoneLine(1)(t)
		f.closeBy()
		want := f.merge()
		f.fetched()
		f.want(f.find(), Merge{Commit: want})
	})
	t.Run("a squash after other work on a file that one commit changes", func(t *testing.T) {
		t.Parallel()
		f := undone(1)(t)
		f.closeBy()
		want := f.squash()
		f.fetched()
		f.want(f.find(), Merge{Commit: want})
	})
	// The commits before the ones that are looked at could be on such a file.
	t.Run("a squash with more commits than are looked at", func(t *testing.T) {
		t.Parallel()
		f := undone(1)(t)
		f.others(maxLine)
		f.squash()
		f.fetched()
		if m, err := FindMerge(t.Context(), filepath.Join(f.dir, ".git"), f.base, f.landed, runBranch); err == nil || !strings.Contains(err.Error(), "--merged") {
			t.Errorf("FindMerge() = %+v, %v; want an error that names --merged", m, err)
		}
	})
	t.Run("the newest commit is compared, also when it is not the last one listed", func(t *testing.T) {
		t.Parallel()
		f := undone(1)(t)
		f.put("extra.go", extra)
		first := f.commit("tmp", "notes\n")
		second := f.commit(shop, goFile(map[string]string{"Sell": "\tpay()\n"}))
		f.fetched()
		m := f.find()
		f.want(m, Merge{Altered: []string{second, first}})
		f.shows(m.Diff, "// extra")
		if !strings.Contains(m.Diff, second) {
			t.Errorf("the command does not compare the newest commit, %s: %s", second, m.Diff)
		}
	})
	t.Run("other work on a file that is not the change's is not listed", func(t *testing.T) {
		t.Parallel()
		f := undone(1)(t)
		f.commit("tmp", "other notes\n")
		f.fetched()
		f.want(f.find(), Merge{})
	})
}

// An empty commit of the part can take a further change in a rebase, and the next commit is then all that the part does.
func TestAPartWithAnEmptyCommit(t *testing.T) {
	t.Parallel()
	for name, merge := range map[string]func(f *forge) string{
		"a rebase with a file added to it": func(f *forge) string { f.commit("extra.go", extra); f.git("cherry-pick", f.landed); return "HEAD" },
		"a squash":                         func(f *forge) string { return f.squash() },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := delivered(t, func(f *forge) {
				f.commitAll("empty")
				f.commit(shop, goFile(map[string]string{"Sell": "\tpay()\n"}))
			})
			c := f.git("rev-parse", merge(f))
			f.fetched()
			f.want(f.find(), Merge{Altered: []string{c}})
		})
	}
}

// Each commit of a rebase does as much as its own commit of the part. One that does less leaves the rest, and what else a
// reviewer did, in a commit before the rebase.
func TestACommitThatDoesLessIsNoStepOfARebase(t *testing.T) {
	t.Parallel()
	sell, open := goFile(map[string]string{"Sell": "\tpay()\n"}), goFile(map[string]string{"Open": "\tcash()\n"})
	both := goFile(map[string]string{"Open": "\tcash()\n", "Sell": "\tpay()\n"})
	for name, c := range map[string]struct{ part, first, second func(f *forge) }{
		"nothing": {func(f *forge) { f.commit(shop, sell) },
			func(f *forge) { f.extra(); f.commit(shop, sell) }, func(f *forge) { f.commitAll("empty") }},
		"half of the lines": {func(f *forge) { f.commit(shop, both) },
			func(f *forge) { f.extra(); f.commit(shop, open) }, func(f *forge) { f.commit(shop, both) }},
		"half of what is deleted": {func(f *forge) { f.commit(shop, strings.Replace(sell, "\tend()\n", "", 2)) },
			func(f *forge) { f.extra(); f.commit(shop, strings.Replace(goFile(nil), "\tend()\n", "", 1)) },
			func(f *forge) { f.commit(shop, strings.Replace(sell, "\tend()\n", "", 2)) }},
		"all but the mode": {func(f *forge) { f.mode(shop); f.commit(shop, sell) },
			func(f *forge) { f.extra(); f.mode(shop); f.commitAll("the mode") }, func(f *forge) { f.commit(shop, sell) }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			price := func(f *forge) { f.commit("price.go", "package shop\n") }
			f := delivered(t, func(f *forge) { c.part(f); price(f) })
			c.first(f)
			c.second(f)
			price(f)
			f.fetched()
			m := f.find()
			if m.Commit != "" || len(m.Altered) == 0 {
				t.Fatalf("FindMerge() = %+v; want the commits that may be the merge", m)
			}
			f.shows(m.Diff, "// extra")
		})
	}
}

// Empty commits after a squash that holds more than the part are no rebase of it, though they leave the right files.
func TestEmptyCommitsAreNoRebase(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		part func(f *forge)
		n    int
	}{
		"two, and the part deletes a file": {func(f *forge) {
			f.commit(shop, goFile(map[string]string{"Sell": "\tpay()\n"}))
			f.git("rm", "-q", till)
			f.commitAll("remove the till")
		}, 2},
		"three, and the part renames a file": {func(f *forge) {
			f.commit(shop, goFile(map[string]string{"Sell": "\tpay()\n"}))
			f.git("mv", till, "desk.go")
			f.commitAll("rename the till")
			f.commit("price.go", "package shop\n")
		}, 3},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := delivered(t, c.part)
			f.elsewhere()
			altered := f.squash(func() { f.put("extra.go", "package shop // extra\n") })
			for range c.n {
				f.commitAll("empty")
			}
			f.fetched()
			m := f.find()
			f.want(m, Merge{Altered: []string{altered}})
			f.shows(m.Diff, "// extra")
		})
	}
}

// others puts n empty commits on trunk.
func (f *forge) others(n int) {
	f.Helper()
	var in strings.Builder
	from := f.git("rev-parse", "HEAD")
	for i := range n {
		fmt.Fprintf(&in, "commit refs/heads/trunk\nmark :%d\ncommitter x <x@example.com> 0 +0000\ndata 0\nfrom %s\n", i+1, from)
		from = fmt.Sprintf(":%d", i+1)
	}
	repo := git.Repo{GitDir: filepath.Join(f.dir, ".git"), WorkTree: f.dir}
	err := repo.PipeIn(f.Context(), strings.NewReader(in.String()), func(r io.Reader) error { _, err := io.Copy(io.Discard, r); return err }, "fast-import", "--quiet")
	if err != nil {
		f.Fatal(err)
	}
}

// Only the newest commits are looked at, and an answer that did not see them all is no "no".
func TestMoreCommitsThanAreLookedAt(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		squash        bool
		others        int
		found, refuse bool
	}{
		"the merge is the oldest one looked at": {true, maxLine - 1, true, false},
		"the merge is one before":               {true, maxLine, false, true},
		"no merge, and all are looked at":       {false, maxLine, false, false},
		"no merge, and one is not looked at":    {false, maxLine + 1, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := one(t)
			want := ""
			if c.squash {
				want = f.squash()
			}
			f.others(c.others)
			f.fetched()
			m, err := FindMerge(t.Context(), filepath.Join(f.dir, ".git"), f.base, f.landed, runBranch)
			if (err != nil) != c.refuse {
				t.Fatalf("FindMerge() = %+v, %v; want an error: %v", m, err, c.refuse)
			}
			if err != nil && (!strings.Contains(err.Error(), "--merged") || !strings.Contains(err.Error(), "1000")) {
				t.Errorf("the error does not say what to do: %v", err)
			}
			if !c.found {
				want = ""
			}
			if m.Commit != want {
				t.Errorf("the merge is %q, want %q", m.Commit, want)
			}
		})
	}
}

// A part whose commits undo each other changes no file, so any commit that changes none would pass for it.
func TestAPartThatChangesNothing(t *testing.T) {
	t.Parallel()
	f := delivered(t, func(f *forge) {
		f.commit(shop, goFile(map[string]string{"Sell": "\tpay()\n"}))
		f.commit(shop, goFile(nil))
	})
	f.commitAll("empty")
	f.fetched()
	if m, err := FindMerge(t.Context(), filepath.Join(f.dir, ".git"), f.base, f.landed, runBranch); err == nil || !strings.Contains(err.Error(), "no file") {
		t.Errorf("FindMerge() = %+v, %v; want an error that says it changes no file", m, err)
	}
}

// A partial clone lacks files that the search reads. The error says so, and what it says to run mends it.
func TestAPartialClone(t *testing.T) {
	t.Parallel()
	f := three(t)
	f.closeBy()
	want := f.squash()
	f.git("checkout", "-q", "main")
	f.git("reset", "-q", "--hard", "trunk")
	f.git("branch", "-q", runBranch, "review")
	f.git("config", "uploadpack.allowFilter", "true")
	clone := filepath.Join(t.TempDir(), "it's a clone")
	if _, err := git.Run(t.Context(), t.TempDir(), "clone", "-q", "--filter=blob:none", "--no-checkout", "file://"+f.dir, clone); err != nil {
		t.Fatal(err)
	}
	f.dir = clone
	gitDir := filepath.Join(clone, ".git")
	_, err := FindMerge(t.Context(), gitDir, f.base, f.landed, runBranch)
	if err == nil {
		t.Fatal("a clone with no blobs gives no error")
	}
	for _, w := range []string{"partial clone", "lacks", "git fetch --refetch --no-filter origin", fmt.Sprintf("%q", gitDir)} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("the error does not say %q: %v", w, err)
		}
	}
	f.git("fetch", "-q", "--refetch", "--no-filter", "origin")
	f.want(f.find(), Merge{Commit: want})
}

// A repository that says no default branch of origin cannot be searched, and the error says what to run.
func TestNoDefaultBranch(t *testing.T) {
	t.Parallel()
	f := one(t)
	f.fetched()
	f.git("symbolic-ref", "-d", "refs/remotes/origin/HEAD")
	if _, err := FindMerge(t.Context(), filepath.Join(f.dir, ".git"), f.base, f.landed, runBranch); err == nil || !strings.Contains(err.Error(), "git remote set-head origin --auto") {
		t.Errorf("no refs/remotes/origin/HEAD: %v; want what to run", err)
	}
}

// shows runs the command as the gate prints it, in a folder that is no repository, and wants text in its output.
func (f *forge) shows(command, text string) {
	f.Helper()
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir = f.TempDir()
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + cmd.Dir, "GIT_CONFIG_NOSYSTEM=1", "GIT_PAGER=cat"}
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), text) {
		f.Errorf("%s\n= %v, and shows no %q:\n%s", command, err, text, out)
	}
}

func TestWhatAsks(t *testing.T) {
	t.Parallel()
	later := func(f *forge) string {
		return f.commit(shop, goFile(map[string]string{"Sell": "\tpay()\n", "Count": "\tcount()\n"}))
	}
	t.Run("a rebase, and a later commit on its files", func(t *testing.T) {
		t.Parallel()
		f := three(t)
		f.elsewhere()
		want := f.rebase()
		ask := later(f)
		f.fetched()
		m := f.find()
		f.want(m, Merge{Commit: want, Ask: []string{ask}})
		f.shows(m.Diff, "count()")
	})
	t.Run("a part of one commit, and a later commit on its files", func(t *testing.T) {
		t.Parallel()
		f := one(t)
		f.elsewhere()
		want := f.squash()
		ask := later(f)
		f.fetched()
		f.want(f.find(), Merge{Commit: want, Ask: []string{ask}})
	})
	t.Run("a rebase with a commit elsewhere, and the branch is there", func(t *testing.T) {
		t.Parallel()
		f := three(t)
		f.elsewhere()
		extra := f.onReview("extra.go", "package shop // extra\n")
		want := f.git("rev-parse", f.rebase()+"~1") // four commits went on trunk, and the part is the first three
		f.fetched()
		m := f.find()
		f.want(m, Merge{Commit: want, Ask: []string{extra}})
		f.shows(m.Diff, "// extra")
	})
	t.Run("a fast-forward with a commit elsewhere, and the branch is there", func(t *testing.T) {
		t.Parallel()
		f := three(t)
		extra := f.onReview("extra.go", "package shop // extra\n")
		f.git("merge", "-q", "--ff-only", "review")
		f.fetched()
		f.want(f.find(), Merge{Commit: f.landed, Ask: []string{extra}})
	})
	t.Run("a rebase of a branch that a reviewer merged work into", func(t *testing.T) {
		t.Parallel()
		f := three(t)
		f.elsewhere()
		f.git("checkout", "-q", "-b", "topic", "review")
		topic := f.commit("extra.go", "package shop // extra\n")
		f.git("checkout", "-q", "review")
		f.git("merge", "-q", "--no-ff", "-m", "topic", "topic")
		f.git("checkout", "-q", "trunk")
		want := f.git("rev-parse", f.rebase()+"~1")
		f.fetched()
		f.want(f.find(), Merge{Commit: want, Ask: []string{topic}})
	})
	// The host rebases the branch itself and then moves the default branch to it, so the reviewer's commit is the same one
	// on both.
	for name, part := range map[string]func(*testing.T) *forge{"three commits": three, "one commit": one} {
		for file, body := range map[string]string{"extra.go": "package shop // extra\n", shop: goFile(map[string]string{"Sell": "\tpay()\n", "Close": "\textra()\n"})} {
			t.Run("a branch of "+name+" that the host rebased, with a further commit on "+file, func(t *testing.T) {
				t.Parallel()
				f := part(t)
				f.elsewhere()
				f.onReview(file, body)
				ask := f.rebase()
				f.git("branch", "-q", "-f", "review", "trunk")
				f.fetched()
				m := f.find()
				f.want(m, Merge{Commit: f.git("rev-parse", ask+"~1"), Ask: []string{ask}})
				f.shows(m.Diff, "extra")
			})
		}
	}
	t.Run("Update branch asks nothing after a rebase", func(t *testing.T) {
		t.Parallel()
		f := three(t)
		f.elsewhere()
		f.update()
		want := f.rebase()
		f.fetched()
		f.want(f.find(), Merge{Commit: want})
	})
}

func TestLaterCommitsOnTheSameFiles(t *testing.T) {
	t.Parallel()
	t.Run("a revert after a squash warns", func(t *testing.T) {
		t.Parallel()
		f := three(t)
		f.elsewhere()
		want := f.squash()
		f.git("revert", "--no-edit", "HEAD")
		revert := f.git("rev-parse", "HEAD")
		f.fetched()
		f.want(f.find(), Merge{Commit: want, Warn: []string{revert}})
	})
	t.Run("one commit in a merge commit, and later work on its files, warns", func(t *testing.T) {
		t.Parallel()
		f := one(t)
		f.elsewhere()
		want := f.merge()
		later := f.commit(shop, goFile(nil))
		f.fetched()
		f.want(f.find(), Merge{Commit: want, Warn: []string{later}})
	})
	t.Run("work elsewhere after a squash says nothing", func(t *testing.T) {
		t.Parallel()
		f := three(t)
		want := f.squash()
		f.elsewhere()
		f.fetched()
		f.want(f.find(), Merge{Commit: want})
	})
	t.Run("a rebase with a commit elsewhere, the branch gone, warns", func(t *testing.T) {
		t.Parallel()
		f := three(t)
		f.elsewhere()
		f.onReview("extra.go", "package shop // extra\n")
		head := f.rebase()
		f.gone = true
		f.fetched()
		f.want(f.find(), Merge{Commit: f.git("rev-parse", head+"~1"), Warn: []string{head}})
	})
	t.Run("work elsewhere after a rebase, the branch there, says nothing", func(t *testing.T) {
		t.Parallel()
		f := three(t)
		f.elsewhere()
		want := f.rebase()
		f.commit("more.txt", "more\n")
		f.fetched()
		f.want(f.find(), Merge{Commit: want})
	})
}

func TestFindingAMergeChangesNothing(t *testing.T) {
	t.Parallel()
	f := three(t)
	f.commit(".gitattributes", "*.go merge=hostile diff=hostile\n")
	f.closeBy()
	want := f.squash()
	f.fetched()
	ran := filepath.Join(t.TempDir(), "ran")
	for _, key := range []string{"merge.hostile.driver", "diff.hostile.command", "diff.hostile.textconv", "core.sshCommand", "core.fsmonitor", "diff.external"} {
		f.git("config", key, "touch '"+ran+"'; false")
	}
	f.git("config", "remote.origin.promisor", "true") // a partial clone would fetch what it lacks, here with core.sshCommand
	f.git("config", "remote.origin.url", "ssh://forge.example/shop.git")
	f.git("config", "merge.hostile.name", "hostile")
	f.put(".git/info/attributes", "* merge=hostile diff=hostile\n")
	f.put(".git/FETCH_HEAD", "what the operator fetched last\n")
	before := digest(t, f.dir)
	f.want(f.find(), Merge{Commit: want})
	if _, err := os.Stat(ran); err == nil {
		t.Error("a program that the operator's config names ran")
	}
	after := digest(t, f.dir)
	for path, was := range before {
		if after[path] != was {
			t.Errorf("%s of the operator's repository changed: %q, and it was %q", path, after[path], was)
		}
	}
	if len(after) != len(before) {
		t.Errorf("the operator's repository has %d files, and it had %d", len(after), len(before))
	}
	// A commit that is not there is an error, and nothing is fetched for it.
	if _, err := FindMerge(t.Context(), filepath.Join(f.dir, ".git"), f.base, strings.Repeat("1", 40), runBranch); err == nil {
		t.Error("a landed commit that the repository lacks gives no error")
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("the missing commit was asked for")
	}
}

// digest is every name below dir with its mode, its time and the hash of its bytes. The time of an object is left out: a
// git that would write one that a borrowed repository has sets its time to now, which only keeps it from a prune.
func digest(t *testing.T, dir string) map[string]string {
	t.Helper()
	all := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		var data []byte
		if !d.IsDir() {
			data, err = os.ReadFile(path)
		}
		when := st.ModTime().String()
		if !d.IsDir() && strings.HasPrefix(path, filepath.Join(dir, ".git", "objects")+"/") {
			when = ""
		}
		all[path] = fmt.Sprintf("%v %v %x", st.Mode(), when, sha256.Sum256(data))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// onPath puts a git before the real one on PATH: script runs first, with the arguments of git and with $REAL, the real one.
func onPath(t *testing.T, script string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nREAL="+shell.Line(real)+"\n"+script+"\nexec \"$REAL\" \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// No git that the search starts may use the network, by the environment that each one gets. And a window of commits that
// share no file with the part costs no merge.
func TestEveryGitIsKeptFromTheNetwork(t *testing.T) {
	f := three(t)
	f.elsewhere()
	for i := range 5 {
		f.commit("other.txt", fmt.Sprintln("more", i))
	}
	f.fetched()
	calls := filepath.Join(t.TempDir(), "calls")
	onPath(t, `echo "$GIT_NO_LAZY_FETCH,${GIT_ALLOW_PROTOCOL-unset} $*" >>`+shell.Line(calls))
	f.want(f.find(), Merge{})
	out, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) < 5 {
		t.Errorf("%d calls of git are logged:\n%s", len(lines), out)
	}
	for _, line := range lines {
		if strings.HasSuffix(line, " version") && len(strings.Fields(line)) == 2 {
			continue // Odin asks which git this is, before its first command: that opens no repository
		}
		if !strings.HasPrefix(line, "1,"+git.NoTransport+" ") {
			t.Errorf("a git that may use the network: %s", line)
		}
		if strings.Contains(line, " merge-tree ") {
			t.Errorf("a merge was made for commits that share no file with the part: %s", line)
		}
	}
}

// A merge that git could not make is an error, and never a "no": the change could be there.
func TestAFailedMergeIsNoAnswer(t *testing.T) {
	refused := func(t *testing.T, f *forge) {
		t.Helper()
		if m, err := FindMerge(t.Context(), filepath.Join(f.dir, ".git"), f.base, f.landed, runBranch); err == nil {
			t.Errorf("FindMerge() = %+v and no error", m)
		}
	}
	// lose deletes the object name, so that git ends a merge that needs it with an error.
	lose := func(f *forge, name string) {
		f.Helper()
		id := f.git("rev-parse", name)
		if err := os.Remove(filepath.Join(f.dir, ".git", "objects", id[:2], id[2:])); err != nil {
			f.Fatal(err)
		}
	}
	t.Run("in a rebase", func(t *testing.T) {
		f := delivered(t, func(f *forge) {
			f.commit(shop, goFile(map[string]string{"Sell": "\tpay(1)\n"}))
			f.commit(shop, goFile(map[string]string{"Sell": "\tpay(2)\n"}))
			f.commit("price.go", "package shop\n")
		})
		f.closeBy()
		f.rebase()
		f.fetched()
		lose(f, f.landed+"~2:"+shop)
		refused(t, f)
	})
	t.Run("after a rename", func(t *testing.T) {
		f := one(t)
		f.git("mv", shop, "store.go")
		f.commit("store.go", strings.Replace(goFile(nil), "func Sell() {\n\tbegin()\n", "func Sell() {\n\tbegin(1)\n", 1))
		c := f.squash()
		f.fetched()
		lose(f, c+"~1:store.go")
		refused(t, f)
	})
	t.Run("in a squash", func(t *testing.T) {
		f := one(t)
		f.squash()
		f.fetched()
		onPath(t, `for a; do [ "$a" != merge-tree ] || exit 128; done`)
		refused(t, f)
	})
}

// A person names a commit by its id, on the line of the default branch after the base, and by nothing else.
func TestNamedMerge(t *testing.T) {
	f := three(t)
	before := f.elsewhere()
	want := f.squash()
	f.commit("another.txt", "x\n")
	f.fetched()
	files := strings.Fields(f.git("diff", "--name-only", f.base, f.landed))
	slices.Sort(files)
	name := func(name string) (string, error) {
		got, same, changes, err := NamedMerge(t.Context(), filepath.Join(f.dir, ".git"), f.base, f.landed, name, runBranch)
		if err == nil && (changes != (got != before) || changes && len(same) != 0 || !changes && !slices.Equal(same, files)) {
			t.Errorf("NamedMerge(%s) says that it changes a file of the part: %v, and that these are as before: %q of %q", name, changes, same, files)
		}
		return got, err
	}
	if got, err := name(before); err != nil || got != before {
		t.Errorf("NamedMerge(%s) = %s, %v", before, got, err)
	}
	for _, id := range []string{want, want[:7], want[:20]} {
		if got, err := name(id); err != nil || got != want {
			t.Errorf("NamedMerge(%s) = %s, %v; want %s", id, got, err, want)
		}
	}
	for id, word := range map[string]string{"trunk": "no commit id", want[:6]: "no commit id", "HEAD": "no commit id", "--all": "no commit id", strings.ToUpper(want): "no commit id",
		f.base: "after " + f.base[:12], f.landed: "first-parent line", strings.Repeat("0", 40): "first-parent line"} {
		if got, err := name(id); err == nil || !strings.Contains(err.Error(), word) {
			t.Errorf("NamedMerge(%s) = %s, %v; want a refusal with %q", id, got, err, word)
		}
	}
}
