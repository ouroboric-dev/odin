//go:build !linux

package cli

import (
	"os"
	"testing"
)

// openTerminal skips the test: only the Linux test opens a pseudo-terminal with the standard library alone.
func openTerminal(t *testing.T) *os.File {
	t.Helper()
	t.Skip("no pseudo-terminal is opened on this system")
	return nil
}
