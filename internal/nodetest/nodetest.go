// Package nodetest finds node for the tests that run the pages' scripts.
package nodetest

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Required is the variable that CI's job sets, to the version of node that it installs. With it set to anything, a test
// that needs node fails where node is not.
const Required = "ODIN_NODE_REQUIRED"

// Node is the path of node. Where node is not installed the test is skipped, or fails when Required is set.
func Node(t testing.TB) string {
	t.Helper()
	// Read also where node is found: go test then keeps a result for this value alone, and another version of node,
	// which the cache does not see by itself, runs the tests again.
	required := os.Getenv(Required)
	// Node reads the scripts itself. A look at each makes go test run the test again when one changed.
	scripts, _ := filepath.Glob("testdata/*/*.js")
	for _, script := range scripts {
		_, _ = os.Stat(script)
	}
	node, err := exec.LookPath("node")
	switch {
	case err != nil && required != "":
		t.Fatalf("node is not installed, and %s says that this job needs it", Required)
	case err != nil:
		t.Skip("node is not installed")
	}
	return node
}
