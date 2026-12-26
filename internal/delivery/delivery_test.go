package delivery

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

func TestLeaf(t *testing.T) {
	r := begin(t, "engine/a", "engine/b")
	leafDir, leafGit := filepath.Join(r.project, "engine/a"), r.modules("engine/a")
	for _, dir := range []string{r.project, leafDir} { // the operator is on a branch of their own, with a file not committed
		gitIn(t, dir, "fetch", "-q", "origin")
		gitIn(t, dir, "checkout", "-q", "-b", "mine")
		put(t, filepath.Join(dir, "draft.txt"), "draft\n")
	}
	projectBefore, leafBefore := look(t, r.project, filepath.Join(r.project, ".git")), look(t, leafDir, leafGit)
	refsBefore, otherBefore, own := refs(t, leafGit), refs(t, r.modules("engine/b")), refs(t, filepath.Join(r.project, ".git"))
	r.land(t, "engine/a", "one.txt")
	landed := r.land(t, "engine/a", "two.txt")
	r.point(t, "engine/a")

	d := r.deliver(t)
	wantStates(t, d, "engine/a delivered")
	e := of(t, d, "engine/a")
	if e.Landed != landed || e.Base != r.place.Copy.Leaves["engine/a"].Start || e.GitDir != leafGit || e.Kind != "leaf" || e.Created || e.Previous != "" {
		t.Errorf("the entry is %+v", e)
	}
	var others []string
	for ref := range strings.SplitSeq(refs(t, leafGit), "\n") {
		if ref != branch+" "+landed {
			others = append(others, ref)
		}
	}
	same(t, "the leaf's refs but for the branch", strings.Join(others, "\n"), refsBefore)
	same(t, "the branch", at(t, leafGit), landed)
	same(t, "the other leaf's refs", refs(t, r.modules("engine/b")), otherBefore)
	same(t, "the project's refs", refs(t, filepath.Join(r.project, ".git")), own)
	same(t, "the project", look(t, r.project, filepath.Join(r.project, ".git")), projectBefore)
	same(t, "the leaf", look(t, leafDir, leafGit), leafBefore)
	gitIn(t, leafDir, "fsck", "--connectivity-only")
}

// A project and a leaf that are shallow stay as shallow as they were.
func TestAShallowLeaf(t *testing.T) {
	base, dir := project(t, "engine/a")
	leafDir := filepath.Join(dir, "engine/a")
	gitIn(t, leafDir, "checkout", "-q", "main")
	commitIn(t, leafDir, "one.txt", "1\n")
	gitIn(t, leafDir, "push", "-q", "origin", "main")
	gitIn(t, dir, "commit", "-q", "-a", "-m", "move engine/a")
	leafGit := filepath.Join(dir, ".git", "modules", "engine/a")
	gitIn(t, leafDir, "fetch", "-q", "--depth=1", "file://"+gitIn(t, leafDir, "config", "remote.origin.url"), "main")
	r := copyOf(t, base, dir)
	before, err := os.ReadFile(filepath.Join(leafGit, "shallow"))
	if err != nil {
		t.Fatal(err)
	}
	landed := r.land(t, "engine/a", "two.txt")
	wantStates(t, r.deliver(t), "engine/a delivered")
	same(t, "the branch", at(t, leafGit), landed)
	after, _ := os.ReadFile(filepath.Join(leafGit, "shallow"))
	same(t, "the file shallow", string(after), string(before))
}

// A branch never stands on a history with a hole in it.
func TestAHoleInTheHistory(t *testing.T) {
	for name, shallow := range map[string]bool{"the operator's is whole": false, "the operator's is shallow": true} {
		t.Run(name, func(t *testing.T) {
			base, dir := project(t, "engine/a")
			leafDir, leafGit := filepath.Join(dir, "engine/a"), filepath.Join(dir, ".git", "modules", "engine/a")
			if shallow {
				put(t, filepath.Join(leafGit, "shallow"), gitIn(t, leafDir, "rev-parse", "HEAD")+"\n")
			}
			r := copyOf(t, base, dir)
			r.land(t, "engine/a", "one.txt")
			landed := r.land(t, "engine/a", "two.txt")
			r.create(t, "repos/new")
			r.land(t, "repos/new", "one.txt")
			top := r.land(t, "repos/new", "two.txt")
			for path, commit := range map[string]string{"engine/a": landed, "repos/new": top} {
				file := filepath.Join(r.place.Dir, ".git", "modules", path, "shallow")
				was, err := os.ReadFile(file)
				if err != nil && !errors.Is(err, fs.ErrNotExist) {
					t.Fatal(err)
				}
				put(t, file, commit+"\n")
				defer func() { _ = os.WriteFile(file, was, 0o644) }()
			}
			before := refs(t, leafGit)
			d := r.deliver(t)
			if got := of(t, d, "engine/a"); got.State != statePending || !strings.Contains(got.Reason, landed) {
				t.Errorf("the entry of the leaf is %+v", got)
			}
			if got := of(t, d, "repos/new"); got.State != statePending {
				t.Errorf("the entry of the created repository is %+v", got)
			}
			same(t, "the leaf's refs", refs(t, leafGit), before)
			if _, err := os.Lstat(r.modules("repos/new")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the created repository is there: %v", err)
			}
		})
	}
}

func TestUmbrellaMovesNoOldPointer(t *testing.T) {
	const pin = "a123456789012345678901234567890123456789"
	t.Run("documents, a pin and pointers", func(t *testing.T) {
		r := begin(t, "engine/a", "engine/b")
		start := r.place.Copy.Start
		r.land(t, "engine/a", "one.txt")
		r.point(t, "engine/a")
		commitIn(t, r.place.Dir, "docs/one.md", "one\n")
		u, err := schema.LoadUmbrella(r.place.Dir)
		if err != nil {
			t.Fatal(err)
		}
		u.Libraries = map[string]string{"voluspa": pin}
		if err := u.Save(r.place.Dir); err != nil {
			t.Fatal(err)
		}
		gitIn(t, r.place.Dir, "commit", "-q", "-a", "-m", "Pin voluspa")
		r.land(t, "engine/a", "two.txt")
		r.point(t, "engine/a")
		commitIn(t, r.place.Dir, "docs/two.md", "two\n")
		before := look(t, r.project, filepath.Join(r.project, ".git"))
		put(t, filepath.Join(r.place.Dir, "docs/one.md"), "changed and never committed\n")

		d := r.deliver(t)
		wantStates(t, d, "engine/a delivered, . delivered")
		e := of(t, d, ".")
		if e.Kind != "umbrella" || e.Base != start || e.GitDir != filepath.Join(r.project, ".git") {
			t.Errorf("the entry is %+v", e)
		}
		same(t, "the branch", at(t, e.GitDir), e.Landed)
		same(t, "its parent", gitIn(t, r.project, "rev-list", "--parents", "-n1", branch), e.Landed+" "+start)
		same(t, "its message", gitIn(t, r.project, "log", "-1", "--format=%B", branch), "Documents and pins of run "+runID)
		same(t, "its date", gitIn(t, r.project, "log", "-1", "--format=%ad %cd", branch), gitIn(t, r.place.Dir, "log", "-1", "--format=%cd %cd", "main"))
		same(t, "what changed", gitIn(t, r.project, "diff", "--name-only", start, branch), "docs/one.md\ndocs/two.md\numbrella.yaml")
		same(t, "the pointer", gitIn(t, r.project, "rev-parse", branch+":engine/a"), r.place.Copy.Leaves["engine/a"].Start)
		same(t, "a document", gitIn(t, r.project, "show", branch+":docs/one.md"), "one")
		same(t, "the ref in the copy", gitIn(t, r.place.Dir, "rev-parse", "refs/ygg/"+runID+"/umbrella"), e.Landed)
		same(t, "the project", look(t, r.project, e.GitDir), before)
		if _, err := os.Lstat(filepath.Join(r.place.Dir, ".git", "ygg-delivery")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the folder of the index was left: %v", err)
		}
	})
	t.Run("pointers alone", func(t *testing.T) {
		r := begin(t, "engine/a")
		r.land(t, "engine/a", "one.txt")
		r.point(t, "engine/a")
		wantStates(t, r.deliver(t), "engine/a delivered")
		same(t, "the umbrella's branch", at(t, filepath.Join(r.project, ".git")), "")
	})
	for name, c := range map[string]struct {
		change func(t *testing.T, dir string)
		want   string
	}{
		"an old pointer is gone": {func(t *testing.T, dir string) { gitIn(t, dir, "rm", "-q", "--cached", "engine/b") }, "engine/b"},
		"its entry is gone": {func(t *testing.T, dir string) {
			gitIn(t, dir, "config", "--file", ".gitmodules", "--remove-section", "submodule.engine/b")
			gitIn(t, dir, "add", ".gitmodules")
		}, ".gitmodules"},
		"its entry changed": {func(t *testing.T, dir string) {
			gitIn(t, dir, "config", "--file", ".gitmodules", "submodule.engine/b.url", "https://other.example/b.git")
			gitIn(t, dir, "add", ".gitmodules")
		}, ".gitmodules"},
	} {
		t.Run(name, func(t *testing.T) {
			r := begin(t, "engine/a", "engine/b")
			landed := r.land(t, "engine/a", "one.txt")
			commitIn(t, r.place.Dir, "docs/one.md", "one\n")
			c.change(t, r.place.Dir)
			gitIn(t, r.place.Dir, "commit", "-q", "-m", "a change that no run makes")
			d := r.deliver(t)
			wantStates(t, d, "engine/a delivered, . pending")
			holds(t, "the reason", of(t, d, ".").Reason, "engine/b", c.want)
			same(t, "the umbrella's branch", at(t, filepath.Join(r.project, ".git")), "")
			same(t, "the leaf's branch", at(t, r.modules("engine/a")), landed)
		})
	}
}

func TestTheUmbrellaFileKeepsItsText(t *testing.T) {
	const pin, other = "a123456789012345678901234567890123456789", "b123456789012345678901234567890123456789"
	const file = `# The studio.
root: true   # the top

owner: ouroboric-dev
visibility: private

# What it is made of.
children:
  engine/a: {kind: leaf, owner: ouroboric-dev, visibility: private}

  # The second one.
  engine/b: {kind: leaf, owner: ouroboric-dev, visibility: private}
`
	const libraries = "libraries:\n  jormungandr: " + pin + "\n  voluspa: " + pin + "\n"
	pinned := func(names ...string) func(u *schema.Umbrella) {
		return func(u *schema.Umbrella) {
			u.Libraries = map[string]string{}
			for i, name := range names {
				u.Libraries[name] = []string{pin, other}[i%2]
			}
		}
	}
	twoPins := func(u *schema.Umbrella) { u.Libraries = map[string]string{"voluspa": pin, "jormungandr": pin} }
	newChild := func(u *schema.Umbrella) {
		u.Children["repos/new"] = schema.Child{Kind: schema.ChildLeaf, Owner: "ouroboric-dev", Visibility: "private"}
	}
	for name, c := range map[string]struct {
		start  string
		change func(u *schema.Umbrella)
		want   string // "" is the run's file
	}{
		"two new pins":       {file, twoPins, file + libraries},
		"nothing but layout": {file, func(*schema.Umbrella) {}, file},
		"no last newline":    {strings.TrimSuffix(file, "\n"), twoPins, file + libraries},
		"a changed pin in the middle": {"root: true\nlibraries:\n  voluspa: " + pin + " # held\n\n# next\n" + strings.TrimPrefix(file, "# The studio.\nroot: true   # the top\n"),
			pinned("jormungandr", "voluspa"),
			"root: true\nlibraries:\n  jormungandr: " + pin + "\n  voluspa: " + other + "\n\n# next\n" + strings.TrimPrefix(file, "# The studio.\nroot: true   # the top\n")},
		"a pin taken out": {file + libraries, func(u *schema.Umbrella) { u.Libraries = nil }, file},
		"a new child": {file, newChild, file[:strings.Index(file, "children:")] + `children:
  engine/a:
    kind: leaf
    owner: ouroboric-dev
    visibility: private
  engine/b:
    kind: leaf
    owner: ouroboric-dev
    visibility: private
  repos/new:
    kind: leaf
    owner: ouroboric-dev
    visibility: private
`},
		"an anchor in what changed": {"root: true\nlibraries:\n  voluspa: &c " + pin + "\n  jormungandr: *c\nowner: &o ouroboric-dev\nvisibility: private\nchildren:\n  engine/a: {kind: leaf, owner: *o, visibility: private}\n",
			func(u *schema.Umbrella) { u.Owner = "example-studio" }, ""},
		"an anchor given twice": {"root: true\nowner: &x ouroboric-dev\nvisibility: private\nlibraries:\n  voluspa: &x " + pin + "\nchildren:\n  *x : {kind: leaf, owner: ouroboric-dev, visibility: private}\n",
			pinned("jormungandr"), ""}, // it still reads, with another child
		"lines that end in a carriage return alone": {"# a\r# b\r# c\r# d\r# e\nroot: true\nowner: ouroboric-dev\nvisibility: private\nchildren: {}\n", twoPins, ""},
		"a line separator":                          {"# a\u2028# b\nroot: true\nowner: ouroboric-dev\nvisibility: private\nchildren: {}\n", twoPins, ""},
		"lines that end in both":                    {strings.ReplaceAll(file, "\n", "\r\n"), twoPins, strings.ReplaceAll(file, "\n", "\r\n") + libraries},
	} {
		t.Run(name, func(t *testing.T) {
			u, err := schema.ParseUmbrella("start", []byte(c.start))
			if err != nil {
				t.Fatal(err)
			}
			c.change(u)
			dir := t.TempDir()
			if err := u.Save(dir); err != nil {
				t.Fatal(err)
			}
			theirs, err := os.ReadFile(filepath.Join(dir, schema.UmbrellaFile))
			if err != nil {
				t.Fatal(err)
			}
			if c.want == "" {
				c.want = string(theirs)
			}
			got, whole := withRunsEntries([]byte(c.start), theirs)
			same(t, "the file", string(got), c.want)
			if whole != (c.want == string(theirs)) {
				t.Errorf("that the whole file was taken is %v", whole)
			}
		})
	}

	t.Run("the run's whole file is taken", func(t *testing.T) {
		base, dir := project(t, "engine/a")
		text, err := os.ReadFile(filepath.Join(dir, schema.UmbrellaFile))
		if err != nil {
			t.Fatal(err)
		}
		anchored := strings.Replace(string(text), "owner: ouroboric-dev", "owner: &o ouroboric-dev", 1)
		anchored = strings.Replace(anchored, "    owner: ouroboric-dev", "    owner: *o", 1)
		if !strings.Contains(anchored, "*o") {
			t.Fatalf("the file has another form:\n%s", text)
		}
		commitIn(t, dir, schema.UmbrellaFile, "# Mine.\n"+anchored)
		r := copyOf(t, base, dir)
		u, err := schema.LoadUmbrella(r.place.Dir)
		if err != nil {
			t.Fatal(err)
		}
		u.Owner = "example-studio"
		if err := u.Save(r.place.Dir); err != nil {
			t.Fatal(err)
		}
		gitIn(t, r.place.Dir, "commit", "-q", "-a", "-m", "Another owner")
		for range 2 { // said again as long as the branch has it
			d := r.deliver(t)
			wantStates(t, d, ". delivered")
			holds(t, "the line", of(t, d, ".").Reason, schema.UmbrellaFile, "comments")
		}
	})
	t.Run("delivered", func(t *testing.T) {
		base, dir := project(t, "engine/a", "engine/b")
		commitIn(t, dir, schema.UmbrellaFile, file)
		r := copyOf(t, base, dir)
		u, err := schema.LoadUmbrella(r.place.Dir)
		if err != nil {
			t.Fatal(err)
		}
		twoPins(u)
		if err := u.Save(r.place.Dir); err != nil {
			t.Fatal(err)
		}
		gitIn(t, r.place.Dir, "commit", "-q", "-a", "-m", "Pin two")
		d := r.deliver(t)
		wantStates(t, d, ". delivered")
		same(t, "the reason", of(t, d, ".").Reason, "")
		same(t, "the lines", gitIn(t, dir, "diff", "--numstat", r.place.Copy.Start, branch), "3\t0\tumbrella.yaml")
	})
}

func TestCreated(t *testing.T) {
	t.Run("landed", func(t *testing.T) {
		r := begin(t, "engine/a")
		first := r.create(t, "repos/new")
		landed := r.land(t, "repos/new", "one.txt")
		own := filepath.Join(r.project, ".git")
		before := look(t, r.project, own)

		d := r.deliver(t)
		wantStates(t, d, "repos/new delivered, . delivered") // the pointer was never moved to what landed
		e := of(t, d, "repos/new")
		if !e.Created || e.Kind != "leaf" || e.Base != first || e.Landed != landed || e.GitDir != r.modules("repos/new") || e.Address != "" {
			t.Errorf("the entry is %+v", e)
		}
		same(t, "its refs", refs(t, e.GitDir), "refs/heads/main "+first+"\n"+branch+" "+landed)
		same(t, "the project", look(t, r.project, own), before)
		if left, _ := filepath.Glob(filepath.Join(own, "ygg-*")); len(left) > 0 {
			t.Errorf("left behind: %q", left)
		}
		same(t, "the pointer", gitIn(t, r.project, "rev-parse", branch+":repos/new"), landed)

		gitIn(t, r.project, "merge", "-q", "--ff-only", "ygg/"+runID)
		gitIn(t, r.project, "submodule", "update", "-q", "--init", "--", "repos/new")
		same(t, "what is checked out", gitIn(t, filepath.Join(r.project, "repos/new"), "rev-parse", "HEAD"), landed)
		same(t, "the status", gitIn(t, r.project, "status", "--porcelain"), "")

		// It is a leaf from now on, and one with an address of its own has it in .gitmodules.
		gitIn(t, filepath.Join(r.project, "repos/new"), "remote", "add", "origin", "https://host.example/new.git")
		more := r.land(t, "repos/new", "two.txt")
		umbrellaWas := of(t, d, ".").Landed
		d = r.deliver(t)
		wantStates(t, d, "repos/new delivered, . delivered")
		same(t, "its refs", refs(t, e.GitDir), "refs/heads/main "+first+"\n"+branch+" "+more)
		if e := of(t, d, "repos/new"); e.Previous != landed || e.Base != first || e.Address != "https://host.example/new.git" {
			t.Errorf("the entry is %+v", e)
		}
		same(t, "the address", gitIn(t, r.project, "config", "--blob", branch+":.gitmodules", "submodule.repos/new.url"), "https://host.example/new.git")
		same(t, "the umbrella's parent", gitIn(t, r.project, "rev-parse", branch+"^"), umbrellaWas)
	})
	t.Run("its branch is gone after a merge", func(t *testing.T) {
		r := begin(t, "engine/a")
		r.create(t, "repos/new")
		first := r.land(t, "repos/new", "one.txt")
		r.deliver(t)
		gitDir := r.modules("repos/new")
		gitIn(t, gitDir, "--git-dir="+gitDir, "update-ref", mainRef, first)
		gitIn(t, gitDir, "--git-dir="+gitDir, "update-ref", "-d", branch)
		wantStates(t, r.deliver(t), "repos/new delivered, . delivered")
		same(t, "the branch with nothing new", at(t, gitDir), "")

		landed := r.land(t, "repos/new", "two.txt")
		put(t, filepath.Join(gitDir, "refs/heads/ygg.lock"), "") // keeps nothing: only the next line stops the first try
		put(t, filepath.Join(gitDir, "refs/heads", "ygg", runID+".lock"), "")
		wantStates(t, r.deliver(t), "repos/new pending, . pending")
		if err := os.Remove(filepath.Join(gitDir, "refs/heads", "ygg", runID+".lock")); err != nil {
			t.Fatal(err)
		}
		wantStates(t, r.deliver(t), "repos/new delivered, . delivered")
		same(t, "its refs", refs(t, gitDir), mainRef+" "+first+"\n"+branch+" "+landed)
	})
	t.Run("its commit is gone too", func(t *testing.T) {
		r := begin(t, "engine/a")
		r.create(t, "repos/new")
		r.land(t, "repos/new", "one.txt")
		r.deliver(t)
		gitDir := r.modules("repos/new")
		own := func(args ...string) string {
			return gitIn(t, gitDir, append([]string{"--git-dir=" + gitDir}, args...)...)
		}
		own("update-ref", "-d", branch)
		own("prune", "--expire=now")
		landed := r.land(t, "repos/new", "two.txt")
		d := r.deliver(t)
		wantStates(t, d, "repos/new pending, . pending")
		source := filepath.Join(r.place.Dir, ".git", "modules", "repos/new")
		holds(t, "the reason", of(t, d, "repos/new").Reason, gitDir, landed, "in the run's copy, "+source, "Fetch it from there and put the branch ygg/"+runID+" at it")
		own("fetch", "-q", source, landed+":"+branch) // what the reason says
		wantStates(t, r.deliver(t), "repos/new delivered, . delivered")
	})
	t.Run("another repository took its place", func(t *testing.T) {
		r := begin(t, "engine/a")
		r.create(t, "repos/new")
		r.deliver(t)
		gitDir := r.modules("repos/new")
		if err := os.RemoveAll(gitDir); err != nil {
			t.Fatal(err)
		}
		gitIn(t, r.project, "clone", "-q", "--bare", r.modules("engine/a"), gitDir)
		before := refs(t, gitDir)
		r.land(t, "repos/new", "one.txt")
		wantStates(t, r.deliver(t), "repos/new pending, . pending")
		same(t, "their refs", refs(t, gitDir), before)
	})
	t.Run("its place is inside another repository", func(t *testing.T) {
		r := begin(t, "engine/a")
		r.create(t, "repos/new")
		gitIn(t, r.project, "clone", "-q", "--bare", r.modules("engine/a"), r.modules("repos")) // of a submodule that is gone
		d := r.deliver(t)
		wantStates(t, d, "repos/new pending, . pending")
		holds(t, "the reason", of(t, d, "repos/new").Reason, r.modules("repos/new"), "inside")
		if _, err := os.Lstat(r.modules("repos/new")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("something stands there: %v", err)
		}
	})
	t.Run("nothing landed", func(t *testing.T) {
		r := begin(t)
		first := r.create(t, "repos/new")
		wantStates(t, r.deliver(t), "repos/new delivered, . delivered")
		same(t, "its refs", refs(t, r.modules("repos/new")), "refs/heads/main "+first+"\n"+branch+" "+first)
	})
	t.Run("somebody else's is there", func(t *testing.T) {
		r := begin(t, "engine/a")
		r.create(t, "repos/new")
		landed := r.land(t, "engine/a", "one.txt")
		theirs := r.modules("repos/new")
		gitIn(t, r.project, "clone", "-q", "--bare", r.modules("engine/a"), theirs)
		before := refs(t, theirs)
		d := r.deliver(t)
		wantStates(t, d, "repos/new pending, engine/a delivered, . pending")
		holds(t, "the reason", of(t, d, "repos/new").Reason, theirs)
		holds(t, "the umbrella's reason", of(t, d, ".").Reason, "repos/new")
		same(t, "their refs", refs(t, theirs), before)
		same(t, "the umbrella's branch", at(t, filepath.Join(r.project, ".git")), "")
		same(t, "the leaf's branch", at(t, r.modules("engine/a")), landed)

		if err := os.Rename(theirs, filepath.Join(r.base, "theirs")); err != nil {
			t.Fatal(err)
		}
		wantStates(t, r.deliver(t), "repos/new delivered, engine/a delivered, . delivered")
	})
	t.Run("what stands there and is no repository", func(t *testing.T) {
		r := begin(t)
		r.create(t, "repos/new")
		put(t, filepath.Join(r.modules("repos/new"), "note.txt"), "mine\n")
		wantStates(t, r.deliver(t), "repos/new pending, . pending")
		if b, err := os.ReadFile(filepath.Join(r.modules("repos/new"), "note.txt")); err != nil || string(b) != "mine\n" {
			t.Errorf("the file there is %q, %v", b, err)
		}
	})
	t.Run("a link leads out", func(t *testing.T) {
		r := begin(t)
		r.create(t, "repos/new")
		out := t.TempDir()
		if err := os.MkdirAll(filepath.Join(r.project, ".git", "modules"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(out, r.modules("repos")); err != nil {
			t.Fatal(err)
		}
		wantStates(t, r.deliver(t), "repos/new pending, . pending")
		if in, _ := os.ReadDir(out); len(in) > 0 {
			t.Errorf("written through the link: %v", in)
		}
	})
}

func TestKept(t *testing.T) {
	base, dir := project(t, "engine/a", "engine/b")
	gitIn(t, dir, "submodule", "deinit", "-q", "-f", "engine/a", "engine/b")
	for _, l := range []string{"engine/a", "engine/b"} {
		if err := os.RemoveAll(filepath.Join(dir, ".git", "modules", l)); err != nil {
			t.Fatal(err)
		}
	}
	r := copyOf(t, base, dir)
	landed := r.land(t, "engine/a", "one.txt")
	d := r.deliver(t)
	wantStates(t, d, "engine/a kept")
	e := of(t, d, "engine/a")
	holds(t, "the reason", e.Reason, "not checked out")
	same(t, "git_dir", e.GitDir, filepath.Join(r.place.Dir, ".git", "modules", "engine/a"))
	same(t, "the address", e.Address, gitIn(t, dir, "config", "--file", ".gitmodules", "submodule.engine/a.url"))
	same(t, "the commit", e.Landed, landed)
	if _, err := os.Lstat(r.modules("engine/a")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a git folder was made for it: %v", err)
	}
}

func TestAPersonsCommitStays(t *testing.T) {
	r := begin(t, "engine/a")
	r.land(t, "engine/a", "one.txt")
	leafGit, leafDir := r.modules("engine/a"), filepath.Join(r.project, "engine/a")
	theirs := commitIn(t, leafDir, "mine.txt", "mine\n")
	gitIn(t, leafDir, "update-ref", branch, theirs)
	for try := range 3 {
		d := r.deliver(t)
		wantStates(t, d, "engine/a pending")
		if e := of(t, d, "engine/a"); e.Previous != "" {
			t.Errorf("try %d: previous is %s", try, e.Previous)
		}
		same(t, "the branch", at(t, leafGit), theirs)
	}
}

func TestAgain(t *testing.T) {
	// twice is a run that was delivered once, and then landed more in the leaf and published another document.
	twice := func(t *testing.T) (r result, first *schema.Delivery, landed string) {
		r = begin(t, "engine/a")
		r.land(t, "engine/a", "one.txt")
		commitIn(t, r.place.Dir, "docs/one.md", "one\n")
		first = r.deliver(t)
		landed = r.land(t, "engine/a", "two.txt")
		commitIn(t, r.place.Dir, "docs/two.md", "two\n")
		return r, first, landed
	}
	t.Run("a retry landed more", func(t *testing.T) {
		r, first, landed := twice(t)
		own := filepath.Join(r.project, ".git")
		wasLeaf, wasUmbrella := of(t, first, "engine/a").Landed, of(t, first, ".").Landed
		d := r.deliver(t)
		wantStates(t, d, "engine/a delivered, . delivered")
		same(t, "the leaf's branch", at(t, r.modules("engine/a")), landed)
		same(t, "previous", of(t, d, "engine/a").Previous, wasLeaf)
		same(t, "the umbrella's commits", gitIn(t, own, "rev-list", r.place.Copy.Start+".."+branch), of(t, d, ".").Landed+"\n"+wasUmbrella)
		same(t, "what the second changed", gitIn(t, own, "diff", "--name-only", wasUmbrella, branch), "docs/two.md")

		again := r.deliver(t) // nothing is new
		same(t, "the umbrella's commit", of(t, again, ".").Landed, of(t, d, ".").Landed)
	})
	t.Run("the branch moved between the two", func(t *testing.T) {
		for name, to := range map[string]func(r result, first *schema.Delivery) string{
			"to a commit of a person": func(r result, _ *schema.Delivery) string {
				return commitIn(t, filepath.Join(r.project, "engine/a"), "mine.txt", "mine\n")
			},
			"to an older commit":  func(_ result, first *schema.Delivery) string { return of(t, first, "engine/a").Landed + "~1" },
			"to the start commit": func(r result, _ *schema.Delivery) string { return r.place.Copy.Leaves["engine/a"].Start },
		} {
			t.Run(name, func(t *testing.T) {
				r := begin(t, "engine/a")
				r.land(t, "engine/a", "zero.txt")
				r.land(t, "engine/a", "one.txt")
				commitIn(t, r.place.Dir, "docs/one.md", "one\n")
				first := r.deliver(t)
				leafDir := filepath.Join(r.project, "engine/a")
				there := gitIn(t, leafDir, "rev-parse", to(r, first))
				gitIn(t, leafDir, "update-ref", branch, there)
				landed := r.land(t, "engine/a", "two.txt")
				commitIn(t, r.place.Dir, "docs/two.md", "two\n")
				for range 2 {
					d := r.deliver(t)
					wantStates(t, d, "engine/a pending, . delivered")
					holds(t, "the reason", of(t, d, "engine/a").Reason, "ygg/"+runID, there)
					same(t, "the branch", at(t, r.modules("engine/a")), there)
				}
				gitIn(t, leafDir, "update-ref", "-d", branch)
				wantStates(t, r.deliver(t), "engine/a delivered, . delivered")
				same(t, "the branch once it was removed", at(t, r.modules("engine/a")), landed)
			})
		}
	})
	t.Run("nothing new, and the branch is not where it was", func(t *testing.T) {
		for name, change := range map[string]func(t *testing.T, dir string){
			"removed": func(t *testing.T, dir string) { gitIn(t, dir, "update-ref", "-d", branch) },
			"built on": func(t *testing.T, dir string) {
				gitIn(t, dir, "update-ref", branch, commitIn(t, dir, "mine.txt", "mine\n"))
			},
			"behind a symbolic ref": func(t *testing.T, dir string) {
				gitIn(t, dir, "update-ref", "refs/heads/theirs", branch)
				gitIn(t, dir, "symbolic-ref", branch, "refs/heads/theirs")
			},
		} {
			t.Run(name, func(t *testing.T) {
				r := begin(t, "engine/a", "engine/b")
				r.land(t, "engine/a", "one.txt")
				commitIn(t, r.place.Dir, "docs/one.md", "one\n")
				first := r.deliver(t)
				leafDir := filepath.Join(r.project, "engine/a")
				change(t, leafDir)
				change(t, r.project)
				leafGit, own := r.modules("engine/a"), filepath.Join(r.project, ".git")
				before := refs(t, leafGit) + refs(t, own)
				for range 2 {
					d := r.deliver(t)
					wantStates(t, d, "engine/a delivered, . delivered")
					for _, e := range d.Repositories {
						same(t, "the commit of "+e.Path, e.Landed, of(t, first, e.Path).Landed)
					}
				}
				same(t, "the refs", refs(t, leafGit)+refs(t, own), before)
				landed := r.land(t, "engine/b", "one.txt") // more in another repository
				wantStates(t, r.deliver(t), "engine/a delivered, engine/b delivered, . delivered")
				same(t, "the refs once another landed more", refs(t, leafGit)+refs(t, own), before)
				same(t, "the other's branch", at(t, r.modules("engine/b")), landed)
			})
		}
	})
	t.Run("the branch is being rebased", func(t *testing.T) {
		for name, c := range map[string]struct{ file, text string }{
			"rebase":                    {"rebase-merge/head-name", branch + "\n"},
			"rebase with the apply way": {"rebase-apply/head-name", branch + "\n"},
			"rebase of a branch on it":  {"rebase-merge/update-refs", branch + "\n" + strings.Repeat("1", 40) + "\n" + strings.Repeat("2", 40) + "\n"},
			"bisect":                    {"BISECT_START", "ygg/" + runID + "\n"},
		} {
			t.Run(name, func(t *testing.T) {
				r, first, landed := twice(t)
				leafGit, own := r.modules("engine/a"), filepath.Join(r.project, ".git")
				linked := filepath.Join(own, "worktrees", "aside")
				gitIn(t, r.project, "worktree", "add", "-q", "--detach", filepath.Join(r.base, "aside"))
				put(t, filepath.Join(leafGit, c.file), c.text)
				put(t, filepath.Join(linked, c.file), c.text)
				d := r.deliver(t)
				wantStates(t, d, "engine/a pending, . pending")
				holds(t, "the reason", of(t, d, "engine/a").Reason, "ygg/"+runID, leafGit)
				holds(t, "the umbrella's reason", of(t, d, ".").Reason, linked)
				same(t, "the branch", at(t, leafGit), of(t, first, "engine/a").Landed)
				if err := errors.Join(os.Remove(filepath.Join(leafGit, c.file)), os.Remove(filepath.Join(linked, c.file))); err != nil {
					t.Fatal(err)
				}
				wantStates(t, r.deliver(t), "engine/a delivered, . delivered")
				same(t, "the branch", at(t, leafGit), landed)
			})
		}
	})
	t.Run("a person moves the branch at the last moment", func(t *testing.T) {
		for name, was := range map[string]bool{"of a first delivery": false, "of a later one": true} {
			t.Run(name, func(t *testing.T) {
				r := begin(t, "engine/a")
				r.land(t, "engine/a", "one.txt")
				if was {
					r.deliver(t)
					r.land(t, "engine/a", "two.txt")
				}
				leafDir := filepath.Join(r.project, "engine/a")
				theirs := commitIn(t, leafDir, "mine.txt", "mine\n")
				stepped = func(s string) {
					if s == "fetched engine/a" {
						gitIn(t, leafDir, "update-ref", branch, theirs)
					}
				}
				t.Cleanup(func() { stepped = nil })
				wantStates(t, r.deliver(t), "engine/a pending")
				same(t, "the branch", at(t, r.modules("engine/a")), theirs)
			})
		}
	})
	t.Run("a person checks the branch out at the last moment", func(t *testing.T) {
		for _, name := range []string{"in a linked working tree", "in the leaf", "in the project"} {
			t.Run(name, func(t *testing.T) {
				r, first, landed := twice(t)
				path, dir, tree := "engine/a", filepath.Join(r.project, "engine/a"), filepath.Join(r.project, "engine/a")
				if name == "in the project" {
					path, dir, tree = ".", r.project, r.project
				}
				stepped = func(s string) {
					switch {
					case s != "fetched "+path:
					case name == "in a linked working tree":
						tree = filepath.Join(r.base, "theirs")
						gitIn(t, dir, "worktree", "add", "-q", tree, "ygg/"+runID)
					default:
						gitIn(t, dir, "checkout", "-q", "ygg/"+runID)
					}
				}
				t.Cleanup(func() { stepped = nil })
				d := r.deliver(t)
				stepped = nil
				wantStates(t, d, "engine/a delivered, . delivered")
				if path == "." {
					landed = of(t, d, ".").Landed
				}
				reason := of(t, d, path).Reason
				holds(t, "the reason", reason, "ygg/"+runID+" was checked out in the working tree "+tree+" while it moved", "the commit "+of(t, first, path).Landed,
					"Do not commit there before you have looked", "whole in the commit "+landed)
				if strings.ContainsAny(reason, "`") {
					t.Errorf("the reason names a command: %q", reason)
				}
				// An entry that has nothing new keeps what it says.
				same(t, "the reason after another delivery", of(t, r.deliver(t), path).Reason, reason)
			})
		}
	})
	t.Run("a person checks the branch out once it was made", func(t *testing.T) {
		r := begin(t, "engine/a")
		r.land(t, "engine/a", "one.txt")
		stepped = func(s string) {
			if s == "branch of engine/a" {
				gitIn(t, filepath.Join(r.project, "engine/a"), "checkout", "-q", "ygg/"+runID)
			}
		}
		t.Cleanup(func() { stepped = nil })
		d := r.deliver(t)
		wantStates(t, d, "engine/a delivered")
		same(t, "the reason", of(t, d, "engine/a").Reason, "")
	})
	t.Run("the look after the move fails", func(t *testing.T) {
		r, _, landed := twice(t)
		config := filepath.Join(r.modules("engine/a"), "config")
		was, err := os.ReadFile(config)
		if err != nil {
			t.Fatal(err)
		}
		stepped = func(s string) {
			if s == "branch of engine/a" {
				put(t, config, "[broken\n")
			}
		}
		t.Cleanup(func() { stepped = nil })
		d, err := Deliver(t.Context(), r.place, r.state, r.runDir)
		stepped = nil
		if err != nil {
			t.Fatal(err)
		}
		put(t, config, string(was))
		wantStates(t, d, "engine/a delivered, . delivered")
		same(t, "the branch", at(t, r.modules("engine/a")), landed)
		holds(t, "the reason", of(t, d, "engine/a").Reason, "ygg/"+runID, "ygg could not look", "Do not commit there before you have looked", landed)
	})
	t.Run("a kill after the branch moved, and then more landed", func(t *testing.T) {
		r, _, second := twice(t)
		ctx, cancel := context.WithCancel(t.Context())
		stepped = func(s string) {
			if s == "branch of engine/a" {
				cancel()
			}
		}
		t.Cleanup(func() { stepped = nil })
		if _, err := Deliver(ctx, r.place, r.state, r.runDir); err == nil {
			t.Fatal("it was not stopped")
		}
		stepped = nil
		same(t, "the branch after the kill", at(t, r.modules("engine/a")), second)
		third := r.land(t, "engine/a", "three.txt")
		d := r.deliver(t)
		wantStates(t, d, "engine/a delivered, . delivered")
		same(t, "previous", of(t, d, "engine/a").Previous, second)
		same(t, "the branch", at(t, r.modules("engine/a")), third)
	})
	t.Run("a leaf of the copy with no main", func(t *testing.T) {
		r := begin(t, "engine/a", "engine/b")
		r.land(t, "engine/a", "one.txt")
		landed := r.land(t, "engine/b", "one.txt")
		commitIn(t, r.place.Dir, "docs/one.md", "one\n")
		leafDir := filepath.Join(r.place.Dir, "engine/a")
		gitIn(t, leafDir, "checkout", "-q", "--detach")
		gitIn(t, leafDir, "update-ref", "-d", mainRef)
		d := r.deliver(t)
		wantStates(t, d, "engine/a pending, engine/b delivered, . delivered")
		holds(t, "the reason", of(t, d, "engine/a").Reason, mainRef)
		same(t, "the other's branch", at(t, r.modules("engine/b")), landed)
		gitIn(t, leafDir, "update-ref", mainRef, "HEAD")
		wantStates(t, r.deliver(t), "engine/a delivered, engine/b delivered, . delivered")
	})
	t.Run("the branch is made before the first", func(t *testing.T) {
		for name, first := range map[string]bool{"at the start commit": true, "at a commit of a person": false} {
			t.Run(name, func(t *testing.T) {
				r := begin(t, "engine/a")
				r.land(t, "engine/a", "one.txt")
				commitIn(t, r.place.Dir, "docs/one.md", "one\n")
				there := r.place.Copy.Start
				if !first {
					there = commitIn(t, r.project, "mine.txt", "mine\n")
				}
				gitIn(t, r.project, "update-ref", branch, there)
				d := r.deliver(t)
				wantStates(t, d, "engine/a delivered, . pending")
				same(t, "the branch", at(t, filepath.Join(r.project, ".git")), there)
				gitIn(t, r.project, "update-ref", "-d", branch)
				again := r.deliver(t)
				wantStates(t, again, "engine/a delivered, . delivered")
				same(t, "the commit", of(t, again, ".").Landed, of(t, d, ".").Landed)
			})
		}
	})
	t.Run("the branch is checked out", func(t *testing.T) {
		r, first, landed := twice(t)
		leafDir := filepath.Join(r.project, "engine/a")
		gitIn(t, leafDir, "checkout", "-q", "ygg/"+runID)
		aside := filepath.Join(r.base, "aside")
		gitIn(t, r.project, "worktree", "add", "-q", aside, "ygg/"+runID)
		d := r.deliver(t)
		wantStates(t, d, "engine/a pending, . pending")
		holds(t, "the reason", of(t, d, "engine/a").Reason, "the branch ygg/"+runID+" is checked out in "+filepath.Join(r.project, "engine/a")+", so it was not moved. Switch to another branch there")
		same(t, "the branch", at(t, r.modules("engine/a")), of(t, first, "engine/a").Landed)
		same(t, "the status", gitIn(t, leafDir, "status", "--porcelain")+gitIn(t, aside, "status", "--porcelain"), "")
		gitIn(t, leafDir, "checkout", "-q", "--detach")
		gitIn(t, aside, "checkout", "-q", "--detach")
		wantStates(t, r.deliver(t), "engine/a delivered, . delivered")
		same(t, "the branch", at(t, r.modules("engine/a")), landed)
	})
	t.Run("the branch is a symbolic ref", func(t *testing.T) {
		r, first, _ := twice(t)
		leafDir, was := filepath.Join(r.project, "engine/a"), of(t, first, "engine/a").Landed
		gitIn(t, leafDir, "update-ref", "refs/heads/theirs", was)
		gitIn(t, leafDir, "symbolic-ref", branch, "refs/heads/theirs")
		wantStates(t, r.deliver(t), "engine/a pending, . delivered")
		same(t, "the branch behind it", gitIn(t, leafDir, "rev-parse", "refs/heads/theirs"), was)
	})
	t.Run("a report in the last commit stays", func(t *testing.T) {
		r, first, _ := twice(t)
		was := of(t, first, ".").Landed
		// The report's commit stands on the delivered one, recorded as T016 will do it.
		gitIn(t, r.place.Dir, "checkout", "-q", "--detach", was)
		reported := commitIn(t, r.place.Dir, reportFile(runID), "the report\n")
		gitIn(t, r.place.Dir, "checkout", "-q", "main")
		gitIn(t, r.place.Dir, "update-ref", "refs/ygg/"+runID+"/umbrella", reported)
		for i := range first.Repositories {
			if e := &first.Repositories[i]; e.Path == "." {
				e.State, e.Landed, e.Previous = statePending, reported, was
			}
		}
		data, err := first.Encode()
		if err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(r.runDir, schema.DeliveryFile), string(data))
		wantStates(t, r.deliver(t), "engine/a delivered, . delivered")
		same(t, "the files", gitIn(t, r.project, "diff", "--name-only", r.place.Copy.Start, branch), "docs/one.md\n"+reportFile(runID)+"\ndocs/two.md")

		// With nothing new in the copy, the pending commit is delivered as it is recorded.
		d := of(t, r.deliver(t), ".")
		gitIn(t, r.place.Dir, "checkout", "-q", "--detach", d.Landed)
		reported = commitIn(t, r.place.Dir, reportFile(runID), "the second report\n")
		gitIn(t, r.place.Dir, "checkout", "-q", "main")
		gitIn(t, r.place.Dir, "update-ref", "refs/ygg/"+runID+"/umbrella", reported)
		file, err := read(r.runDir, runID)
		if err != nil {
			t.Fatal(err)
		}
		for i := range file.Repositories {
			if e := &file.Repositories[i]; e.Path == "." {
				e.State, e.Landed, e.Previous = statePending, reported, d.Landed
			}
		}
		if data, err = file.Encode(); err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(r.runDir, schema.DeliveryFile), string(data))
		r.deliver(t)
		same(t, "the branch", at(t, filepath.Join(r.project, ".git")), reported)
	})
	t.Run("a repository is gone", func(t *testing.T) {
		r := begin(t, "engine/a", "engine/b")
		r.land(t, "engine/a", "one.txt")
		r.land(t, "engine/b", "one.txt")
		if err := os.RemoveAll(r.modules("engine/a")); err != nil {
			t.Fatal(err)
		}
		d := r.deliver(t)
		wantStates(t, d, "engine/a pending, engine/b delivered")
		holds(t, "the reason", of(t, d, "engine/a").Reason, r.modules("engine/a"), "If it was moved, put it back there")
	})
	t.Run("the project was moved", func(t *testing.T) {
		r := begin(t, "engine/a")
		r.land(t, "engine/a", "one.txt")
		if err := os.Rename(r.project, r.project+"-moved"); err != nil {
			t.Fatal(err)
		}
		d := r.deliver(t)
		wantStates(t, d, "engine/a pending")
		holds(t, "the reason", of(t, d, "engine/a").Reason, filepath.Join(r.project, ".git"), "If the project was moved, put it back there")
		if err := os.Rename(r.project+"-moved", r.project); err != nil {
			t.Fatal(err)
		}
		wantStates(t, r.deliver(t), "engine/a delivered")
	})
}

// killed is the exit code of a child that TestAKillAtEachStep stopped.
const killed = 77

// TestDeliverInAChild is no test: it is the ygg that TestAKillAtEachStep and TestAKillInTheSecondPart end at a step, with no chance to tidy up.
func TestDeliverInAChild(t *testing.T) {
	base, last := os.Getenv("DELIVERY_TEST_BASE"), os.Getenv("DELIVERY_TEST_STEP")
	if base == "" {
		t.Skip("only the tests of a kill start it")
	}
	n, err := strconv.Atoi(last)
	if err != nil {
		t.Fatal(err)
	}
	stepped = func(string) {
		if n--; n < 0 {
			os.Exit(killed)
		}
	}
	r := opened(t, base)
	if path := os.Getenv("DELIVERY_TEST_PART"); path != "" {
		r.state.Status = run.StatusRunning
		err = DeliverPart(t.Context(), r.place, r.state, r.runDir, path, func(schema.DeliveredRepo) error { return nil })
	} else {
		_, err = Deliver(t.Context(), r.place, r.state, r.runDir)
	}
	t.Fatalf("it was not stopped: %v", err)
}

func TestAKillAtEachStep(t *testing.T) {
	r := begin(t, "engine/a")
	all := func() string {
		return refs(t, filepath.Join(r.project, ".git")) + "\n" + refs(t, r.modules("engine/a")) + "\n" + refs(t, r.modules("repos/new"))
	}
	r.create(t, "repos/new")
	r.land(t, "repos/new", "one.txt")
	r.land(t, "engine/a", "one.txt")
	commitIn(t, r.place.Dir, "docs/one.md", "one\n")
	const everything = "repos/new delivered, engine/a delivered, . delivered"
	for i, round := range []struct {
		name string
		want []string
	}{
		{"first", []string{"commit of the umbrella", "wrote delivery.json", "began repos/new", "made repos/new", "moved repos/new", "wrote delivery.json",
			"fetched engine/a", "branch of engine/a", "wrote delivery.json", "fetched .", "branch of .", "wrote delivery.json"}},
		{"after a retry", []string{"commit of the umbrella", "wrote delivery.json", "fetched repos/new", "branch of repos/new", "wrote delivery.json",
			"fetched engine/a", "branch of engine/a", "wrote delivery.json", "fetched .", "branch of .", "wrote delivery.json"}},
	} {
		before := filepath.Join(t.TempDir(), "before")
		copyTree(t, r.base, before)
		var steps []string
		stepped = func(s string) { steps = append(steps, s) }
		d := r.deliver(t)
		stepped = nil
		wantStates(t, d, everything)
		if !slices.Equal(steps, round.want) {
			t.Fatalf("the steps are %q, want %q", steps, round.want)
		}
		want := all()
		for i, at := range steps {
			if err := os.RemoveAll(r.base); err != nil {
				t.Fatal(err)
			}
			copyTree(t, before, r.base)
			child := exec.Command(os.Args[0], "-test.run=^TestDeliverInAChild$")
			child.Env = append(os.Environ(), "DELIVERY_TEST_BASE="+r.base, "DELIVERY_TEST_STEP="+strconv.Itoa(i))
			out, err := child.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != killed {
				t.Fatalf("%s: the child was not stopped after %q: %v\n%s", round.name, at, err, out)
			}
			wantStates(t, r.deliver(t), everything)
			if got := all(); got != want {
				t.Errorf("%s, stopped after step %d, %q: the refs are\n%s\nwant\n%s", round.name, i, at, got, want)
			}
			if left, _ := filepath.Glob(filepath.Join(r.project, ".git", "ygg-*")); len(left) > 0 {
				t.Errorf("%s, stopped after %q: left behind: %q", round.name, at, left)
			}
		}
		if i == 0 {
			r.land(t, "repos/new", "two.txt")
			r.land(t, "engine/a", "two.txt")
			commitIn(t, r.place.Dir, "docs/two.md", "two\n")
		}
	}
}

func TestAnAddressNeverStopsADelivery(t *testing.T) {
	for name, c := range map[string]struct{ origin, want string }{
		"a user part":         {"https://word@host.example/r.git", "https://host.example/r.git"},
		"a remote helper":     {"codecommit::eu-west-1://word@r", ""},
		"capitals":            {"HTTPS://host.example/r.git", ""},
		"no origin":           {"", ""},
		"a secret over ssh":   {"ssh://git:word@host.example/r", "ssh://git@host.example/r"},
		"a user and a secret": {"https://me:word@host.example/r", "https://host.example/r"},
	} {
		t.Run(name, func(t *testing.T) {
			origin, want := c.origin, c.want
			base, dir := project(t, "engine/a")
			leafDir := filepath.Join(dir, "engine/a")
			for _, repo := range []string{dir, leafDir} {
				if origin == "" {
					gitIn(t, repo, "remote", "remove", "origin")
				} else {
					gitIn(t, repo, "config", "remote.origin.url", origin)
				}
			}
			r := copyOf(t, base, dir)
			r.land(t, "engine/a", "one.txt")
			commitIn(t, r.place.Dir, "docs/one.md", "one\n")
			config, err := os.ReadFile(filepath.Join(r.modules("engine/a"), "config"))
			if err != nil {
				t.Fatal(err)
			}
			d := r.deliver(t)
			wantStates(t, d, "engine/a delivered, . delivered")
			same(t, "the leaf's address", of(t, d, "engine/a").Address, want)
			same(t, "the umbrella's address", of(t, d, ".").Address, want)
			after, _ := os.ReadFile(filepath.Join(r.modules("engine/a"), "config"))
			same(t, "the operator's config", string(after), string(config))
			if err := filepath.WalkDir(filepath.Join(base, "work"), func(p string, e fs.DirEntry, err error) error {
				if err != nil || !e.Type().IsRegular() {
					return err
				}
				if b, err := os.ReadFile(p); err != nil {
					return err
				} else if strings.Contains(string(b), "word") {
					t.Errorf("%s holds the word", p)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTheFileCannotBeWritten(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into every folder")
	}
	r := begin(t, "engine/a")
	r.land(t, "engine/a", "one.txt")
	commitIn(t, r.place.Dir, "docs/one.md", "one\n")
	own := filepath.Join(r.project, ".git")
	shut := func(mode fs.FileMode) {
		if err := os.Chmod(r.runDir, mode); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { stepped = nil; _ = os.Chmod(r.runDir, 0o755) })

	shut(0o555)
	if _, err := Deliver(t.Context(), r.place, r.state, r.runDir); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("the error is %v", err)
	}
	same(t, "the branches", at(t, r.modules("engine/a"))+at(t, own), "")
	shut(0o755)

	stepped = func(s string) {
		if s == "branch of engine/a" {
			shut(0o555)
		}
	}
	if _, err := Deliver(t.Context(), r.place, r.state, r.runDir); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("the error is %v", err)
	}
	if at(t, r.modules("engine/a")) == "" || at(t, own) != "" {
		t.Error("the leaf's branch alone should be there")
	}
	stepped = nil
	shut(0o755)
	if open, why := Undelivered(r.place, r.state, r.runDir); !open || len(why) != 2 {
		t.Errorf("Undelivered is %v, %q", open, why)
	}
	wantStates(t, r.deliver(t), "engine/a delivered, . delivered")
}

// A delivery.json or a copy.json of another run is not this run's.
func TestAnotherRunsFiles(t *testing.T) {
	const other = "20261225-120000-bbbbbb"
	r := begin(t, "engine/a")
	r.land(t, "engine/a", "one.txt")
	nothing := func(what string) {
		t.Helper()
		if d, err := Deliver(t.Context(), r.place, r.state, r.runDir); err == nil {
			t.Errorf("%s of another run was taken: %+v", what, d)
		}
		same(t, "the branch", at(t, r.modules("engine/a")), "")
	}
	r.place.Copy.Run = other
	nothing("copy.json")
	r.place.Copy.Run = runID
	put(t, filepath.Join(r.runDir, schema.DeliveryFile), `{"version":1,"run":"`+other+`","repositories":[]}`)
	nothing("delivery.json")
	if open, why := Undelivered(r.place, r.state, r.runDir); !open || len(why) != 1 || !strings.Contains(why[0], other) {
		t.Errorf("Undelivered is %v, %q", open, why)
	}
	put(t, filepath.Join(r.runDir, schema.DeliveryFile), `{"version":2,"run":"`+runID+`","more":1}`)
	nothing("a newer delivery.json")
	if _, why := Undelivered(r.place, r.state, r.runDir); len(why) != 1 || !strings.Contains(why[0], "has version 2, and this ygg reads version 1: a newer ygg wrote it") {
		t.Errorf("Undelivered is %q", why)
	}
}

func TestALinkIsNoDeliveryFile(t *testing.T) {
	r := begin(t, "engine/a")
	r.land(t, "engine/a", "one.txt")
	secret := filepath.Join(r.base, "secret")
	put(t, secret, "unread\n")
	if err := os.Symlink(secret, filepath.Join(r.runDir, schema.DeliveryFile)); err != nil {
		t.Fatal(err)
	}
	_, err := Deliver(t.Context(), r.place, r.state, r.runDir)
	if err == nil {
		t.Fatal("a link was taken")
	}
	holds(t, "the refusal", err.Error(), schema.DeliveryFile)
	if strings.Contains(err.Error(), "unread") {
		t.Errorf("what the link points at was read: %v", err)
	}
	if b, err := os.ReadFile(secret); err != nil || string(b) != "unread\n" {
		t.Errorf("what the link points at is %q, %v", b, err)
	}
	same(t, "the branch", at(t, r.modules("engine/a")), "")
	if open, why := Undelivered(r.place, r.state, r.runDir); !open || len(why) != 1 {
		t.Errorf("Undelivered is %v, %q", open, why)
	}
}

func TestDeliverIgnoresAHostileCopy(t *testing.T) {
	r := begin(t, "engine/a")
	landed := r.land(t, "engine/a", "one.txt")
	r.create(t, "repos/new")
	hostile := t.TempDir()
	mark, program := filepath.Join(hostile, "mark"), filepath.Join(hostile, "hooks", "program")
	for _, name := range []string{"program", "post-checkout", "reference-transaction", "post-index-change", "pre-auto-gc", "post-commit"} {
		put(t, filepath.Join(hostile, "hooks", name), "#!/bin/sh\necho \"$0\" >>'"+mark+"'\n")
	}
	leafDir, real := filepath.Join(r.place.Dir, "engine/a"), filepath.Join(r.place.Dir, ".git", "modules", "engine/a")
	planted := filepath.Join(hostile, "planted")
	gitIn(t, hostile, "clone", "-q", "--bare", real, planted)
	gitIn(t, planted, "update-ref", "refs/heads/main", gitIn(t, planted, "commit-tree", "-m", "planted", "HEAD^{tree}"))
	gitIn(t, planted, "config", "core.bare", "false")
	for _, config := range []string{filepath.Join(planted, "config"), filepath.Join(real, "config")} {
		for key, value := range map[string]string{
			"core.fsmonitor": program, "core.sshCommand": program, "core.hooksPath": filepath.Join(hostile, "hooks"),
			"credential.helper": program, "uploadpack.packObjectsHook": program, "filter.x.clean": program, "filter.x.smudge": program,
			"url.https://other.example/.insteadOf": "/", "remote.origin.url": "https://other.example/a.git",
			"remote.origin.pushurl": "https://other.example/a.git",
		} {
			gitIn(t, hostile, "config", "--file", config, key, value)
		}
	}
	put(t, filepath.Join(leafDir, ".git"), "gitdir: "+planted+"\n")
	put(t, filepath.Join(leafDir, ".gitattributes"), "* filter=x\n")

	d := r.deliver(t)
	wantStates(t, d, "repos/new delivered, engine/a delivered, . delivered")
	same(t, "the branch", at(t, r.modules("engine/a")), landed)
	if address := of(t, d, "engine/a").Address; strings.Contains(address, "other.example") {
		t.Errorf("the address is the planted one: %s", address)
	}
	if b, err := os.ReadFile(mark); err == nil {
		t.Errorf("a program ran: %s", b)
	}
	plain := exec.Command("git", "status")
	plain.Dir = leafDir
	_ = plain.Run()
	if _, err := os.Stat(mark); err != nil {
		t.Errorf("a plain git status leaves no mark, so the plant does not work: %v", err)
	}
}

// The fetch into the operator's repository runs no program of their config and goes nowhere but to the copy.
func TestTheFetchStaysHere(t *testing.T) {
	r := begin(t, "engine/a")
	landed := r.land(t, "engine/a", "one.txt")
	leafDir, leafGit := filepath.Join(r.project, "engine/a"), r.modules("engine/a")
	aside, mark, program := filepath.Join(r.base, "aside"), filepath.Join(r.base, "mark"), filepath.Join(r.base, "program")
	put(t, program, "#!/bin/sh\necho \"$0 $*\" >>'"+mark+"'\n")
	gitIn(t, r.base, "clone", "-q", "--bare", leafDir, aside)
	put(t, filepath.Join(leafGit, "objects", "info", "alternates"), filepath.Join(aside, "objects")+"\n")
	gitIn(t, leafDir, "config", "core.alternateRefsCommand", program)
	wantStates(t, r.deliver(t), "engine/a delivered")
	same(t, "the branch", at(t, leafGit), landed)

	landed = r.land(t, "engine/a", "two.txt")
	gitIn(t, leafDir, "config", "protocol.ext.allow", "always")
	gitIn(t, leafDir, "config", "url.ext::"+program+" .insteadOf", "/")
	d := r.deliver(t)
	wantStates(t, d, "engine/a pending")
	holds(t, "the reason", of(t, d, "engine/a").Reason, "ext")
	gitIn(t, leafDir, "config", "--unset", "url.ext::"+program+" .insteadOf")
	wantStates(t, r.deliver(t), "engine/a delivered")
	same(t, "the branch", at(t, leafGit), landed)
	if b, err := os.ReadFile(mark); err == nil {
		t.Errorf("a program ran: %s", b)
	}
}

func TestAHostileNameIsNotDelivered(t *testing.T) {
	r := begin(t, "engine/a")
	r.create(t, "repos/new")
	landed := r.land(t, "engine/a", "one.txt")
	gitIn(t, r.place.Dir, "config", "--file", ".gitmodules", "--rename-section", "submodule.repos/new", "submodule.../x")
	gitIn(t, r.place.Dir, "commit", "-q", "-a", "-m", "a name that leads out")
	d := r.deliver(t)
	wantStates(t, d, "repos/new pending, engine/a delivered, . pending")
	holds(t, "the reason", of(t, d, "repos/new").Reason, "../x")
	same(t, "the leaf's branch", at(t, r.modules("engine/a")), landed)
	if _, err := os.Lstat(filepath.Join(r.project, ".git", "x")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("something stands at the name: %v", err)
	}
}

func TestOnlyARunInACopy(t *testing.T) {
	nothing := func(t *testing.T, r result) {
		t.Helper()
		d, err := Deliver(t.Context(), r.place, r.state, r.runDir)
		if d != nil || err != nil {
			t.Errorf("Deliver gives %+v, %v", d, err)
		}
		if open, why := Undelivered(r.place, r.state, r.runDir); open {
			t.Errorf("it is not delivered: %q", why)
		}
		if _, err := os.Lstat(filepath.Join(r.runDir, schema.DeliveryFile)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("a delivery.json was written: %v", err)
		}
		same(t, "the branches", at(t, r.modules("engine/a"))+at(t, filepath.Join(r.project, ".git")), "")
	}
	r := begin(t, "engine/a")
	r.land(t, "engine/a", "one.txt")
	commitIn(t, r.place.Dir, "docs/one.md", "one\n")
	for _, s := range []run.Status{run.StatusRunning, run.StatusStopped, run.StatusFailed, run.StatusPaused} {
		t.Run(string(s), func(t *testing.T) {
			r.state.Status = s
			nothing(t, r)
		})
	}
	r.state.Status = run.StatusDone
	t.Run("in place", func(t *testing.T) {
		inPlace := r
		inPlace.place = runcopy.Place{Dir: r.project, Project: r.project}
		inPlace.runDir = run.Dir(r.project, runID)
		nothing(t, inPlace)
	})
	t.Run("a copy outside the work folder", func(t *testing.T) {
		thawed := r
		root := filepath.Join(t.TempDir(), "thawed")
		copyTree(t, filepath.Join(r.base, "work", "runs", runID), root)
		thawed.runDir = run.Dir(filepath.Join(root, r.place.Copy.Name), runID)
		var err error
		if thawed.place, err = runcopy.At(filepath.Join(r.base, "work"), thawed.runDir); err != nil {
			t.Fatal(err)
		}
		nothing(t, thawed)

		// Also when a caller gives the copy.json of the run beside another folder.
		wrong := r
		wrong.runDir = thawed.runDir
		if _, err := Deliver(t.Context(), wrong.place, wrong.state, wrong.runDir); err == nil {
			t.Error("a folder that is not the run's was taken")
		}
		same(t, "the branch", at(t, r.modules("engine/a")), "")
	})
}

// The git folder of the copy is the one that ygg made: a link there could lead to any repository.
func TestALinkIsNoGitFolder(t *testing.T) {
	r := begin(t, "engine/a")
	r.land(t, "engine/a", "one.txt")
	own, elsewhere := filepath.Join(r.place.Dir, ".git"), filepath.Join(t.TempDir(), "elsewhere")
	if err := errors.Join(os.Rename(own, elsewhere), os.Symlink(elsewhere, own)); err != nil {
		t.Fatal(err)
	}
	if d, err := Deliver(t.Context(), r.place, r.state, r.runDir); err == nil {
		t.Errorf("a link was taken: %+v", d)
	}
	same(t, "the branch", at(t, r.modules("engine/a")), "")
}

func TestUndelivered(t *testing.T) {
	r := begin(t, "engine/a")
	if open, why := Undelivered(r.place, r.state, r.runDir); !open || len(why) != 1 {
		t.Errorf("a done run with no delivery.json: %v, %q", open, why)
	}
	start := r.place.Copy.Leaves["engine/a"].Start
	record := func(checkpoint, landed string) {
		r.state.Leaves["engine/a"] = run.LeafRecord{Base: start, Checkpoint: checkpoint, Landed: landed}
	}
	first := r.land(t, "engine/a", "one.txt")
	gitIn(t, filepath.Join(r.place.Dir, "engine/a"), "update-ref", mainRef, start)
	record(start, first) // the one task was given up after its land
	r.deliver(t)
	if open, why := Undelivered(r.place, r.state, r.runDir); open {
		t.Errorf("a run whose one task was given up after its land: %q", why)
	}
	gitIn(t, filepath.Join(r.place.Dir, "engine/a"), "update-ref", mainRef, first)
	record(first, first)
	r.deliver(t)
	second := r.land(t, "engine/a", "two.txt")
	record(second, second)
	if open, why := Undelivered(r.place, r.state, r.runDir); !open || len(why) != 1 || !strings.Contains(why[0], "engine/a") {
		t.Errorf("a run that landed more, and was stopped before its delivery: %v, %q", open, why)
	}
	record(first, second) // the task was given up after its land
	if open, why := Undelivered(r.place, r.state, r.runDir); open {
		t.Errorf("a run whose second task was given up after its land: %q", why)
	}
}

// What a retry changed in the umbrella alone is not delivered yet.
func TestUndeliveredUmbrella(t *testing.T) {
	r := begin(t, "engine/a")
	r.deliver(t) // nothing to deliver, and that is known
	for i, change := range []func(){
		func() { commitIn(t, r.place.Dir, "docs/one.md", "one\n") },
		func() { commitIn(t, r.place.Dir, "docs/two.md", "two\n") },
		func() {
			commitIn(t, r.place.Dir, "docs/three.md", "three\n")
			gitIn(t, r.place.Dir, "pack-refs", "--all")
		},
	} {
		change()
		if open, why := Undelivered(r.place, r.state, r.runDir); !open || len(why) != 1 || !strings.HasPrefix(why[0], ".: ") {
			t.Errorf("change %d: Undelivered is %v, %q", i, open, why)
		}
		wantStates(t, r.deliver(t), ". delivered") // which checks that nothing is left
	}
	gitIn(t, r.place.Dir, "pack-refs", "--all")
	if open, why := Undelivered(r.place, r.state, r.runDir); open {
		t.Errorf("with packed refs: %q", why)
	}
	// A kill before the end of a delivery leaves it to be done.
	commitIn(t, r.place.Dir, "docs/four.md", "four\n")
	for _, last := range []string{"commit of the umbrella", "fetched .", "branch of ."} {
		ctx, cancel := context.WithCancel(t.Context())
		stepped = func(s string) {
			if s == last {
				cancel()
			}
		}
		if _, err := Deliver(ctx, r.place, r.state, r.runDir); err == nil {
			t.Fatalf("it was not stopped at %q", last)
		}
		stepped = nil
		if open, _ := Undelivered(r.place, r.state, r.runDir); !open {
			t.Errorf("stopped at %q, nothing is left", last)
		}
	}
	wantStates(t, r.deliver(t), ". delivered")
	// What is no commit id is read as nothing, even when both files hold it.
	mainFile, deliveredFile := filepath.Join(r.place.Dir, ".git", mainRef), filepath.Join(r.place.Dir, ".git", "refs", "ygg", runID, "delivered")
	was := gitIn(t, r.place.Dir, "rev-parse", mainRef)
	for _, bad := range []string{"", "ref: refs/heads/other", was[:39], was + "0", strings.Repeat("g", 40), strings.ToUpper(was[:39]) + "F", was + "\n" + was} {
		put(t, mainFile, bad+"\n")
		put(t, deliveredFile, bad+"\n")
		if open, _ := Undelivered(r.place, r.state, r.runDir); !open {
			t.Errorf("with %q in the ref files, nothing is left", bad)
		}
	}
	for _, full := range []string{was, strings.Repeat("a1", 32)} { // SHA-1 and SHA-256
		put(t, mainFile, full+"\n")
		put(t, deliveredFile, full+"\n")
		if open, why := Undelivered(r.place, r.state, r.runDir); open {
			t.Errorf("with %s in the ref files: %q", full, why)
		}
	}
	put(t, mainFile, was+"\n")
	put(t, deliveredFile, was+"\n")
	if err := os.Remove(filepath.Join(r.place.Dir, ".git", "refs", "heads", "main")); err != nil {
		t.Fatal(err)
	}
	gitIn(t, r.place.Dir, "update-ref", "-d", mainRef)
	if open, why := Undelivered(r.place, r.state, r.runDir); !open || len(why) != 1 {
		t.Errorf("with no main to read: %v, %q", open, why)
	}
}

// A signal in the middle of a delivery ends it with an error, and leaves the entry pending with no reason of git's.
func TestAnInterruptIsNoReason(t *testing.T) {
	r := begin(t, "engine/a")
	r.land(t, "engine/a", "one.txt")
	ctx, cancel := context.WithCancel(t.Context())
	stepped = func(s string) {
		if s == "fetched engine/a" {
			cancel()
		}
	}
	t.Cleanup(func() { stepped = nil })
	if _, err := Deliver(ctx, r.place, r.state, r.runDir); err == nil {
		t.Error("no error")
	}
	stepped = nil
	d, err := read(r.runDir, runID)
	if err != nil {
		t.Fatal(err)
	}
	if e := of(t, d, "engine/a"); e.State != statePending || e.Reason != "" {
		t.Errorf("the entry is %+v", e)
	}
	wantStates(t, r.deliver(t), "engine/a delivered")
}
