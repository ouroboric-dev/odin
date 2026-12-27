package runclean

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// The company and its shop, a project of its own, each have a leaf repos/api, and so each a submodule of that name.
const (
	shop    = "products/shop"
	shopAPI = "products/shop/repos/api"
	shopWeb = "products/shop/repos/web"
	ownAPI  = "repos/api"
)

func companyWorld(t *testing.T) world {
	t.Helper()
	leaf := treetest.Node{Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Leaf: true}
	project := treetest.Build(t, treetest.Node{Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Children: map[string]treetest.Node{
		shop:   {Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Children: map[string]treetest.Node{ownAPI: leaf, "repos/web": leaf}},
		ownAPI: leaf,
	}})
	gitIn(t, project, "submodule", "update", "-q", "--init", "--recursive")
	work := t.TempDir()
	c, _, err := runcopy.Make(t.Context(), runcopy.Spec{Work: work, Run: idA, Project: project, Nested: true})
	if err != nil {
		t.Fatal(err)
	}
	w := world{work: work, project: project, base: map[string]string{}}
	w.place = runcopy.Place{Dir: filepath.Join(runcopy.Root(work, idA), c.Name), Project: project, Copy: c}
	w.ref = addRun(t, w.place.Dir, idA, false)
	return w
}

// theMove is what a run did in the shop: its API is at landed, and commit moved the pointer in the shop.
type theMove struct{ landed, commit string }

// movesPointer lands a commit in the shop's API and moves the pointer there, as a pointer node does.
func (w world) movesPointer(t *testing.T, file string) theMove {
	t.Helper()
	landed := commit(t, w.leaf(shopAPI), file)
	return theMove{landed, w.pins(t, ownAPI, fmt.Sprintf("Move %s to %.12s (run %s, node p-t001-move)", ownAPI, landed, idA))}
}

// pins commits in the shop, with this message, that its leaf is where it stands.
func (w world) pins(t *testing.T, leaf, message string) string {
	t.Helper()
	gitIn(t, w.leaf(shop), "add", "--", leaf)
	gitIn(t, w.leaf(shop), "commit", "-q", "-m", message)
	return gitIn(t, w.leaf(shop), "rev-parse", "HEAD")
}

// records writes the run as done, with the commit that landed in the shop's API, "" for none, and a pointer_moved line for each of moved.
func (w world) records(t *testing.T, landed string, moved ...string) {
	t.Helper()
	s := map[string]any{"schema": "ygg.run/v3", "id": idA, "status": string(run.StatusDone)}
	if landed != "" {
		s["leaves"] = map[string]any{shopAPI: map[string]any{"branch": run.Branch(idA), "base": w.place.Copy.Leaves[shopAPI].Start, "checkpoint": landed, "landed": landed}}
	}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(w.ref.Dir, "run.json"), string(data))
	var lines strings.Builder
	for _, c := range moved {
		line, err := json.Marshal(gungnir.Event{Name: gungnir.EventPointerMoved, Commit: c})
		if err != nil {
			t.Fatal(err)
		}
		lines.WriteString(string(line) + "\n")
	}
	write(t, filepath.Join(w.ref.Dir, "ledger.jsonl"), lines.String())
}

// The commits with which a run moved pointers in the shop are no work: the leaf's own commit is delivered. Anything else there keeps the copy.
func TestThePointerMovesOfARunInAProjectBelow(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(t *testing.T, w world){
		"the ledger names the commit": func(t *testing.T, w world) {
			m := w.movesPointer(t, "one.txt")
			w.records(t, m.landed, m.commit)
		},
		"the ledger lost the line, and the pin is what landed": func(t *testing.T, w world) {
			w.records(t, w.movesPointer(t, "one.txt").landed)
		},
		"two moves, of which the ledger names the older one": func(t *testing.T, w world) {
			first := w.movesPointer(t, "one.txt")
			w.records(t, w.movesPointer(t, "two.txt").landed, first.commit)
		},
		"nothing landed in the shop": func(t *testing.T, w world) {
			commit(t, w.leaf(ownAPI), "one.txt")
			w.records(t, "")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := companyWorld(t)
			change(t, w)
			w.deliver(t)
			w.goes(t, false)
		})
	}
	for name, change := range map[string]func(t *testing.T, w world) (number string){
		"no record names the commit": func(t *testing.T, w world) string {
			w.movesPointer(t, "one.txt")
			w.records(t, w.movesPointer(t, "two.txt").landed)
			return "1 commit(s)"
		},
		"a pin that a person moved": func(t *testing.T, w world) string {
			m := w.movesPointer(t, "one.txt")
			gitIn(t, w.leaf(shopWeb), "fetch", "-q", w.theirs(shopAPI), "HEAD")
			gitIn(t, w.leaf(shopWeb), "checkout", "-q", "FETCH_HEAD")
			w.pins(t, "repos/web", "the website of the API")
			w.records(t, m.landed, m.commit)
			return "1 commit(s)"
		},
		"a pin with a file beside it": func(t *testing.T, w world) string {
			m := w.movesPointer(t, "one.txt")
			write(t, filepath.Join(w.leaf(shop), "notes.md"), "mine\n")
			gitIn(t, w.leaf(shop), "add", "--", "notes.md")
			gitIn(t, w.leaf(shop), "commit", "-q", "--amend", "--no-edit")
			w.records(t, m.landed, gitIn(t, w.leaf(shop), "rev-parse", "HEAD"))
			return "1 commit(s)"
		},
		"a file that came and went before the move": func(t *testing.T, w world) string {
			commit(t, w.leaf(shop), "notes.md")
			gitIn(t, w.leaf(shop), "rm", "-q", "--", "notes.md")
			gitIn(t, w.leaf(shop), "commit", "-q", "-m", "no notes")
			m := w.movesPointer(t, "one.txt")
			w.records(t, m.landed, m.commit)
			return "2 commit(s)"
		},
		"a merge": func(t *testing.T, w world) string {
			start := gitIn(t, w.leaf(shop), "rev-parse", "HEAD")
			m := w.movesPointer(t, "one.txt")
			merge := gitIn(t, w.leaf(shop), "commit-tree", "-p", start, "-p", m.commit, "-m", "a merge", m.commit+"^{tree}")
			gitIn(t, w.leaf(shop), "update-ref", "refs/heads/main", merge)
			w.records(t, m.landed, m.commit, merge)
			return "1 commit(s)"
		},
		"a commit with nothing in it": func(t *testing.T, w world) string {
			m := w.movesPointer(t, "one.txt")
			gitIn(t, w.leaf(shop), "commit", "-q", "--allow-empty", "-m", "words of a person")
			w.records(t, m.landed, m.commit, gitIn(t, w.leaf(shop), "rev-parse", "HEAD"))
			return "1 commit(s)"
		},
		"a leaf that is gone": func(t *testing.T, w world) string {
			m := w.movesPointer(t, "one.txt")
			gitIn(t, w.leaf(shop), "rm", "-q", "--cached", "--", "repos/web")
			gitIn(t, w.leaf(shop), "commit", "-q", "-m", "no website")
			w.records(t, m.landed, m.commit, gitIn(t, w.leaf(shop), "rev-parse", "HEAD"))
			return "1 commit(s)"
		},
		"a move whose message a person changed, and no line names it": func(t *testing.T, w world) string {
			m := w.movesPointer(t, "one.txt")
			message := gitIn(t, w.leaf(shop), "log", "-1", "--format=%B")
			gitIn(t, w.leaf(shop), "commit", "-q", "--amend", "-m", message, "-m", "Why the shop needs it.")
			w.records(t, m.landed)
			return "1 commit(s)"
		},
		"a move with the message of another run, and no line names it": func(t *testing.T, w world) string {
			m := w.movesPointer(t, "one.txt")
			message := gitIn(t, w.leaf(shop), "log", "-1", "--format=%B")
			gitIn(t, w.leaf(shop), "commit", "-q", "--amend", "-m", strings.Replace(message, idA, idB, 1))
			w.records(t, m.landed)
			return "1 commit(s)"
		},
		"a tag with words of a person on a move": func(t *testing.T, w world) string {
			m := w.movesPointer(t, "one.txt")
			gitIn(t, w.leaf(shop), "tag", "-a", "-m", "the shop that we showed", "shown", m.commit)
			last := w.movesPointer(t, "two.txt")
			w.records(t, last.landed, m.commit, last.commit)
			return "refs/tags/shown"
		},
		"a ledger that cannot be read": func(t *testing.T, w world) string {
			m := w.movesPointer(t, "one.txt")
			w.records(t, m.landed, m.commit)
			write(t, filepath.Join(w.ref.Dir, "ledger.jsonl"), "no event\n")
			return "cannot tell"
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := companyWorld(t)
			number := change(t, w)
			w.deliver(t)
			w.stays(t, shop+": ", number)
		})
	}
}

// What is only in one of two repositories whose submodules have one name is found, and named by its own path.
func TestWorkInOneOfTwoOfOneName(t *testing.T) {
	t.Parallel()
	for _, path := range []string{ownAPI, shopAPI} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			w := companyWorld(t)
			w.records(t, "")
			w.deliver(t)
			gitIn(t, w.leaf(path), "checkout", "-q", "-b", "mine")
			commit(t, w.leaf(path), "mine.txt")
			said := w.stays(t, path+": 1 commit(s), at refs/heads/mine")
			if other := map[string]string{ownAPI: shopAPI, shopAPI: ownAPI}[path]; strings.Contains(strings.ReplaceAll(said, shopAPI, "<shop's>"), strings.ReplaceAll(other, shopAPI, "<shop's>")+":") {
				t.Errorf("it names %s too:\n%s", other, said)
			}
		})
	}
	t.Run("a repository that the run did not make", func(t *testing.T) {
		t.Parallel()
		w := companyWorld(t)
		w.records(t, "")
		w.deliver(t)
		own := filepath.Join(w.leaf(shop), ".git", "modules", "extra")
		if err := os.MkdirAll(own, 0o755); err != nil {
			t.Fatal(err)
		}
		gitIn(t, own, "init", "-q", "--bare")
		gitIn(t, own, "fetch", "-q", w.theirs(ownAPI), "HEAD")
		mine := gitIn(t, own, "commit-tree", "-m", "mine", "FETCH_HEAD^{tree}")
		gitIn(t, own, "update-ref", "refs/heads/mine", mine)
		w.stays(t, shop+"/extra: 1 commit(s)")
	})
}
