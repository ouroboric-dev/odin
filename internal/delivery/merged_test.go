package delivery

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/git"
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
	out, err := git.Run(f.Context(), f.dir, args...)
	if err != nil {
		f.Fatal(err)
	}
	return out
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
			return []string{f.squash(func() {
				if err := os.Chmod(filepath.Join(f.dir, price), 0o755); err != nil {
					f.Fatal(err)
				}
			})}, "new mode 100755"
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
	names := []string{"it's $(touch ran).go", ":(exclude)a.go", "\nfirst.go", "commit x y z", "[id].tsx", "tab\t.go"}
	part := func(f *forge) {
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
	t.Run("altered", func(t *testing.T) {
		t.Parallel()
		f := delivered(t, part)
		f.elsewhere()
		altered := f.squash(func() { f.put(names[1], "two\n"); f.put(names[0], "three\n") })
		f.fetched()
		m := f.find()
		f.want(m, Merge{Altered: []string{altered}})
		f.shows(m.Diff, "+two")
		f.shows(m.Diff, "+three")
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
