package engine

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/run"
)

// Each reviewer of a loop works in a sandbox of its own on the leaf, read-only, started once for the whole run of the
// loop and stopped when Advance returns (change reviewers-side-by-side). The implementer and the checks stay in the
// leaf's sandbox.
func TestEachReviewerWorksInASandboxOfItsOwn(t *testing.T) {
	t.Parallel()
	const proof = "build.txt:1 holds it now; check unit passed"
	look := "    - actions: [ { run: { argv: [true] } } ]\n      result: { status: ok, report: [ %s ] }\n"
	script := works(2) +
		"  build-spec:\n" + strings.Replace(look, "%s", reviewerFinding("spec-1", "spec", "open", ""), 1) +
		strings.Replace(look, "%s", reviewerFinding("spec-1", "spec", "fixed", proof), 1) +
		"  build-simple:\n" + strings.Replace(look, "%s", "", 1) + strings.Replace(look, "%s", "", 1) +
		"  build-quality:\n" + strings.Replace(look, "%s", "", 1) + strings.Replace(look, "%s", "", 1)
	r, fake := startSandboxed(t, threeReviewers, script)
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusDone || r.State.Loops["build"].State.Attempt != 2 {
		t.Fatalf("Advance() = %+v, %v; want a run that is done in attempt 2", out, err)
	}
	var names []string
	for _, up := range fake.Ups {
		names = append(names, up.Name)
		if strings.HasPrefix(up.Name, "review/") != up.ReadOnly {
			t.Errorf("sandbox %s: read-only %v", up.Name, up.ReadOnly)
		}
	}
	slices.Sort(names[1:]) // the reviewers' sandboxes start side by side
	if !slices.Equal(names, []string{"repos/app", "review/repos/app/quality", "review/repos/app/simple", "review/repos/app/spec"}) {
		t.Errorf("the sandboxes that came up: %v; want the leaf's and each reviewer's, each once over two attempts", names)
	}
	var reviewed []string
	for i, c := range fake.Execs {
		if len(c.Argv) == 1 && c.Argv[0] == "true" {
			reviewed = append(reviewed, fake.ExecEnvs[i])
		}
	}
	slices.Sort(reviewed)
	if !slices.Equal(reviewed, []string{"review/repos/app/quality", "review/repos/app/quality", "review/repos/app/simple", "review/repos/app/simple",
		"review/repos/app/spec", "review/repos/app/spec"}) {
		t.Errorf("the reviewers' commands ran in %v; want each in its own sandbox", reviewed)
	}
	if len(fake.Downs) != 4 || len(r.State.Sandboxes) != 0 {
		t.Errorf("%d sandboxes stopped, %v still recorded; want all four stopped when Advance returns", len(fake.Downs), r.State.Sandboxes)
	}
}

// The reviewers' sandboxes start one after another, each waited for until it is up, and the reviewers then run side by
// side (B-369): three starts in the same instant made rootless podman fail one of them ("crun: mount devpts").
func TestTheReviewersSandboxesStartOneAfterAnother(t *testing.T) {
	t.Parallel()
	script, seen := roundScript(t, "{ in: 10, out: 10, turns: 1 }")
	r, fake := startSandboxed(t, threeReviewers, script)
	var mu sync.Mutex
	starting, most := 0, 0
	fake.BeforeUp = func(spec gungnir.SandboxSpec) error {
		if !strings.HasPrefix(spec.Name, "review/") {
			return nil
		}
		mu.Lock()
		starting++
		most = max(most, starting)
		mu.Unlock()
		time.Sleep(100 * time.Millisecond) // a start takes time; another that begins meanwhile overlaps it
		mu.Lock()
		starting--
		mu.Unlock()
		return nil
	}
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want a run that is done", out, err)
	}
	if most != 1 {
		t.Errorf("%d reviewers' sandboxes were starting at once; want one at a time", most)
	}
	for rv, n := range seenBy(t, seen) {
		if n != 3 {
			t.Errorf("reviewer %s saw %d reviewer(s) started; want all 3, side by side once their sandboxes are up", rv, n)
		}
	}
}
