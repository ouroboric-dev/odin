package fixture

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/ouroboric-dev/odin/internal/lock"
)

// Hold takes the lock of the run in runDir, <project>/.factory/runs/<id>, as a ygg at work on the run holds it, writes
// "holding <runDir>" to out, and keeps the lock until ctx ends; then it lets go. A generated run whose status is
// running reads as running while Hold holds its lock, and as interrupted without it. It refuses a folder that holds no
// run.json, and a lock another process holds (lock.ErrHeld).
func Hold(ctx context.Context, runDir string, out io.Writer) error {
	if _, err := os.Stat(filepath.Join(runDir, "run.json")); err != nil {
		return fmt.Errorf("%s holds no run: %w", runDir, err)
	}
	release, err := lock.Take(filepath.Join(runDir, "lock"))
	if err != nil {
		return err
	}
	defer release()
	if _, err := fmt.Fprintf(out, "holding %s\n", runDir); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}
