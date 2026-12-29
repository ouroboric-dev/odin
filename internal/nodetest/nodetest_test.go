package nodetest

import (
	"os"
	"path/filepath"
	"testing"
)

// ended is a test that records how Node ended it.
type ended struct {
	testing.TB
	how string
}

func (e *ended) Helper()               {}
func (e *ended) Skip(...any)           { e.how = "skipped" }
func (e *ended) Fatalf(string, ...any) { e.how = "failed" }

// Where node is missing, a test that needs it is skipped, and fails in a job that says it needs node.
//
// serial: changes PATH and the variable.
func TestAMissingNodeFailsWhereItIsRequired(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for value, want := range map[string]string{"": "skipped", "1": "failed"} {
		t.Setenv(Required, value)
		e := &ended{}
		Node(e)
		if e.how != want {
			t.Errorf("%s=%q: the test was %q, want %q", Required, value, e.how, want)
		}
	}
}

func TestNodeIsFoundOnPath(t *testing.T) {
	dir := t.TempDir()
	node := filepath.Join(dir, "node")
	if err := os.WriteFile(node, []byte("#!/bin/sh\n"), 0o700); err != nil { //nolint:gosec // a program must be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv(Required, "1")
	e := &ended{}
	if got := Node(e); got != node || e.how != "" {
		t.Errorf("Node() = %q, %q; want %q and the test going on", got, e.how, node)
	}
}
