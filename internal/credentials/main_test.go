package credentials

import (
	"os"
	"testing"

	"github.com/ouroboric-dev/odin/internal/programtest"
)

// No credential's command of a test reaches a program of the machine.
func TestMain(m *testing.M) { os.Exit(programtest.Main(m.Run)) }
