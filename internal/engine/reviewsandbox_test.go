package engine

import (
	"context"
	"slices"
	"strings"
	"testing"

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
	want := []string{"repos/app", "review/repos/app/spec", "review/repos/app/simple", "review/repos/app/quality"}
	if !slices.Equal(names, want) {
		t.Errorf("the sandboxes that came up: %v, want %v, each once over two attempts", names, want)
	}
	var reviewed []string
	for i, c := range fake.Execs {
		if len(c.Argv) == 1 && c.Argv[0] == "true" {
			reviewed = append(reviewed, fake.ExecEnvs[i])
		}
	}
	if !slices.Equal(reviewed, append(want[1:], want[1:]...)) {
		t.Errorf("the reviewers' commands ran in %v; want each in its own sandbox", reviewed)
	}
	if len(fake.Downs) != 4 || len(r.State.Sandboxes) != 0 {
		t.Errorf("%d sandboxes stopped, %v still recorded; want all four stopped when Advance returns", len(fake.Downs), r.State.Sandboxes)
	}
}
