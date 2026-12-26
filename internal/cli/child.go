package cli

import (
	"errors"
	"io"
	"os/exec"
	"time"
)

// runShown runs a program whose output a person sees. It waits for that program alone: another one that it started and left
// behind may hold the output for as long as it lives. What that one prints later is lost, and it may end at such a print.
func runShown(cmd *exec.Cmd, out, err io.Writer) error {
	cmd.Stdout, cmd.Stderr = out, err
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); !errors.Is(err, exec.ErrWaitDelay) {
		return err
	}
	return nil // it ended well
}
