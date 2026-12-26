package delivery

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// part delivers the part at path while the run goes on, and returns what delivery.json then says and the commits that the
// caller was told of.
func (r result) part(t *testing.T, path string) (d *schema.Delivery, told []string) {
	t.Helper()
	r.state.Status = run.StatusRunning
	defer func() { r.state.Status = run.StatusDone }()
	if err := DeliverPart(t.Context(), r.place, r.state, r.runDir, path, func(e schema.DeliveredRepo) error {
		told = append(told, e.Path+" "+e.Landed)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	d, err := read(r.runDir, runID)
	if err != nil {
		t.Fatal(err)
	}
	if d == nil {
		d = &schema.Delivery{}
	}
	return d, told
}

// A part is in the operator's repository while the run goes on, alone in delivery.json, and the end of the run adds the rest.
func TestDeliverAPart(t *testing.T) {
	t.Run("one after the other", func(t *testing.T) {
		r := begin(t, "repos/api", "repos/web")
		first := r.land(t, "repos/api", "one.txt")
		r.point(t, "repos/api")
		theirs := look(t, r.project, filepath.Join(r.project, ".git")) + look(t, filepath.Join(r.project, "repos/api"), r.modules("repos/api"))
		d, told := r.part(t, "repos/api")
		wantStates(t, d, "repos/api delivered")
		if want := []string{"repos/api " + first}; !slices.Equal(told, want) {
			t.Errorf("the caller was told of %q, want %q", told, want)
		}
		same(t, "the branch", at(t, r.modules("repos/api")), first)
		same(t, "the project's branch", at(t, filepath.Join(r.project, ".git")), "")
		same(t, "the checkout", look(t, r.project, filepath.Join(r.project, ".git"))+look(t, filepath.Join(r.project, "repos/api"), r.modules("repos/api")), theirs)

		// Nothing landed since: nothing is written, and the caller is told nothing. A branch that the person removed stays away.
		gitIn(t, r.project, "--git-dir="+r.modules("repos/api"), "update-ref", "-d", branch)
		var steps []string
		stepped = func(s string) { steps = append(steps, s) }
		t.Cleanup(func() { stepped = nil })
		if _, told := r.part(t, "repos/api"); len(told) != 0 || len(steps) != 0 {
			t.Errorf("a second delivery told %q and did %q", told, steps)
		}
		stepped = nil
		same(t, "the branch that was removed", at(t, r.modules("repos/api")), "")

		second := r.land(t, "repos/web", "two.txt")
		d, _ = r.part(t, "repos/web")
		wantStates(t, d, "repos/api delivered, repos/web delivered")
		same(t, "the second branch", at(t, r.modules("repos/web")), second)

		commitIn(t, r.place.Dir, "docs/one.md", "one\n")
		if open, _ := Undelivered(r.place, r.state, r.runDir); !open {
			t.Error("the run is done, its project is not delivered, and Undelivered says that nothing is left")
		}
		wantStates(t, r.deliver(t), "repos/api delivered, repos/web delivered, . delivered")
		same(t, "the branch that was removed, at the end", at(t, r.modules("repos/api")), "")
	})
	t.Run("on top of the start of the part", func(t *testing.T) {
		r := begin(t, "repos/api")
		start := r.land(t, "repos/api", "theirs.txt") // main moved there, as at the start of a part
		r.state.Parts = []run.PartRecord{{Part: schema.Part{Repository: "repos/api"}}}
		if d, told := r.part(t, "repos/api"); len(d.Repositories) != 0 || len(told) != 0 {
			t.Errorf("a part that has not started was delivered: %+v", d.Repositories)
		}
		r.state.Parts[0].Start = start
		if d, told := r.part(t, "repos/api"); len(d.Repositories) != 0 || len(told) != 0 {
			t.Errorf("a part in which nothing landed was delivered: %+v", d.Repositories)
		}
		landed := r.land(t, "repos/api", "one.txt")
		d, _ := r.part(t, "repos/api")
		wantStates(t, d, "repos/api delivered")
		if e := d.Repositories[0]; e.Base != start || e.Landed != landed {
			t.Errorf("the part was delivered from %s to %s, want %s to %s", e.Base, e.Landed, start, landed)
		}
	})
	t.Run("a repository in which nothing landed", func(t *testing.T) {
		r := begin(t, "repos/api")
		d, told := r.part(t, "repos/api")
		wantStates(t, d, "")
		same(t, "the branch", at(t, r.modules("repos/api")), "")
		if len(told) != 0 {
			t.Errorf("the caller was told of %q", told)
		}
	})
	t.Run("a branch that a person made", func(t *testing.T) {
		r := begin(t, "repos/api", "repos/web")
		theirs := gitIn(t, filepath.Join(r.project, "repos/api"), "rev-parse", "HEAD")
		gitIn(t, filepath.Join(r.project, "repos/api"), "update-ref", branch, theirs)
		landed := r.land(t, "repos/api", "one.txt")
		d, told := r.part(t, "repos/api")
		wantStates(t, d, "repos/api pending")
		holds(t, "the reason", of(t, d, "repos/api").Reason, "ygg/"+runID, theirs)
		if len(told) != 0 {
			t.Errorf("the caller was told of %q", told)
		}
		r.land(t, "repos/web", "two.txt")
		d, _ = r.part(t, "repos/web")
		wantStates(t, d, "repos/api pending, repos/web delivered")
		holds(t, "the reason, after another part", of(t, d, "repos/api").Reason, "ygg/"+runID, theirs)
		same(t, "the person's branch", at(t, r.modules("repos/api")), theirs)

		gitIn(t, filepath.Join(r.project, "repos/api"), "update-ref", "-d", branch)
		d, told = r.part(t, "repos/api")
		wantStates(t, d, "repos/api delivered, repos/web delivered")
		if want := []string{"repos/api " + landed}; !slices.Equal(told, want) {
			t.Errorf("the caller was told of %q, want %q", told, want)
		}
	})
	t.Run("more landed after a delivery", func(t *testing.T) {
		r := begin(t, "repos/api")
		first := r.land(t, "repos/api", "one.txt")
		r.part(t, "repos/api")
		second := r.land(t, "repos/api", "two.txt")
		d, _ := r.part(t, "repos/api")
		wantStates(t, d, "repos/api delivered")
		same(t, "previous", of(t, d, "repos/api").Previous, first)
		same(t, "the branch", at(t, r.modules("repos/api")), second)
	})
	t.Run("the caller cannot keep what it is told", func(t *testing.T) {
		r := begin(t, "repos/api")
		r.land(t, "repos/api", "one.txt")
		r.state.Status = run.StatusRunning
		full := errors.New("the disk is full")
		if err := DeliverPart(t.Context(), r.place, r.state, r.runDir, "repos/api", func(schema.DeliveredRepo) error { return full }); !errors.Is(err, full) {
			t.Fatalf("DeliverPart() = %v, want %v", err, full)
		}
		d, told := r.part(t, "repos/api")
		wantStates(t, d, "repos/api delivered")
		if len(told) != 1 {
			t.Errorf("the caller is told %q the next time, want the part once", told)
		}
	})
	t.Run("a path that is no leaf of the copy", func(t *testing.T) {
		r := begin(t, "repos/api")
		if err := DeliverPart(t.Context(), r.place, r.state, r.runDir, "repos/other", nil); err == nil {
			t.Error("it was taken")
		}
	})
	t.Run("a run in place", func(t *testing.T) {
		r := begin(t, "repos/api")
		dir := run.Dir(r.project, runID)
		if err := DeliverPart(t.Context(), runcopy.Place{Dir: r.project, Project: r.project}, r.state, dir, "repos/api", nil); err != nil {
			t.Error(err)
		}
		if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("something was written: %v", err)
		}
	})
}

// The first part is delivered. A kill at any step of the second one ends, with the same call and the end of the run, in the refs of a
// run that was not killed, and what the first part's entry says stays.
func TestAKillInTheSecondPart(t *testing.T) {
	r := begin(t, "repos/api", "repos/web")
	r.land(t, "repos/api", "one.txt")
	d, _ := r.part(t, "repos/api")
	first := of(t, d, "repos/api")
	r.land(t, "repos/web", "two.txt")
	commitIn(t, r.place.Dir, "docs/one.md", "one\n")
	all := func() string {
		return refs(t, filepath.Join(r.project, ".git")) + "\n" + refs(t, r.modules("repos/api")) + "\n" + refs(t, r.modules("repos/web"))
	}
	before := filepath.Join(t.TempDir(), "before")
	copyTree(t, r.base, before)
	var steps []string
	stepped = func(s string) { steps = append(steps, s) }
	r.part(t, "repos/web")
	stepped = nil
	if want := []string{"wrote delivery.json", "fetched repos/web", "branch of repos/web", "told of repos/web", "wrote delivery.json"}; !slices.Equal(steps, want) {
		t.Fatalf("the steps are %q, want %q", steps, want)
	}
	during := all()
	r.deliver(t)
	want := all()
	for i, step := range steps {
		if err := os.RemoveAll(r.base); err != nil {
			t.Fatal(err)
		}
		copyTree(t, before, r.base)
		child := exec.Command(os.Args[0], "-test.run=^TestDeliverInAChild$")
		child.Env = append(os.Environ(), "DELIVERY_TEST_BASE="+r.base, "DELIVERY_TEST_STEP="+strconv.Itoa(i), "DELIVERY_TEST_PART=repos/web")
		out, err := child.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != killed {
			t.Fatalf("the child was not stopped after %q: %v\n%s", step, err, out)
		}
		d, told := r.part(t, "repos/web")
		wantStates(t, d, "repos/api delivered, repos/web delivered")
		if of(t, d, "repos/api") != first {
			t.Errorf("stopped after %q: the first part's entry is %+v, was %+v", step, of(t, d, "repos/api"), first)
		}
		if last := i == len(steps)-1; last != (len(told) == 0) {
			t.Errorf("stopped after %q: the caller is told of %q", step, told)
		}
		same(t, "the refs after a stop at "+step, all(), during)
		r.deliver(t)
		same(t, "the refs at the end, after a stop at "+step, all(), want)
	}
}
