package git

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"
)

// OperatorPush is one push with the operator's own git settings: Commit goes to Branch, a branch by its short name, at Remote, which is
// the name of a remote or an address.
type OperatorPush struct {
	GitDir string // the repository to push from
	Dir    string // the folder that git runs in: a remote with a relative path is found from there
	Remote string
	Commit string
	Branch string
}

// PushAsOperator is the one host git that keeps the operator's settings: their config files, their credential helper and their ssh.
// It pushes the one branch, with hooks off, no submodule, no tag and no force. The commit is named and not the local branch, so what
// arrives is what the caller looked at. Whatever git and the remote say goes to said. It can ask in the terminal. What the environment
// says of a repository or a setting (GIT_DIR, GIT_CONFIG_COUNT) is taken out: only files count.
func PushAsOperator(ctx context.Context, p OperatorPush, said io.Writer) error {
	about, err := Run(ctx, p.GitDir, "rev-parse", "--local-env-vars")
	if err != nil {
		return err
	}
	drop := append(strings.Fields(about), "GIT_NAMESPACE") // which the list lacks: the branch would arrive under another name
	args := slices.Concat([]string{"--git-dir=" + p.GitDir, "-c", "core.hooksPath=/dev/null"}, hooksOff(),
		[]string{"push", "--no-verify", "--no-recurse-submodules", "--no-follow-tags", "--", p.Remote, p.Commit + ":refs/heads/" + p.Branch})
	cmd := exec.CommandContext(ctx, "git", args...)
	if cmd.Err == nil {
		cmd.Err = checkGit(ctx, cmd.Path)
	}
	cmd.Dir = p.Dir
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); !slices.Contains(drop, name) {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Stdout, cmd.Stderr = said, said
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	// ErrWaitDelay is a git that ended well, while a program that it started, such as the shared connection of an ssh, holds its output open.
	if err := cmd.Run(); err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return fmt.Errorf("git push of %s: %w", p.Branch, err)
	}
	return nil
}
