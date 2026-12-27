package cli

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/run"
)

// A resume that is refused after it stopped a sandbox says the volume that stayed, before the refusal, and once.
// serial: sets the credential's variable.
func TestARefusedResumeSaysTheVolumeThatStayed(t *testing.T) {
	c := newClaudeRun(t, "sonnet")
	r, err := run.Start(context.Background(), c.options)
	if err != nil {
		t.Fatal(err)
	}
	env := func(name string) gungnir.Env {
		return gungnir.Env{Name: name, Container: name, Workdir: filepath.Join(c.dir, "repos/app")}
	}
	r.State.Sandboxes = map[string]gungnir.Env{"a-volume": env("a-volume"), "b-stuck": env("b-stuck")}
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	id := r.State.ID
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	c.box.DownErr = func(e gungnir.Env) error {
		if e.Name == "a-volume" {
			return &sandbox.VolumeLeftError{Err: errors.New("volume rm aaa")}
		}
		return errors.New("made-up: the container does not stop")
	}
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", gatewayToken)
	var out, errOut bytes.Buffer
	cmd := &command{ctx: t.Context(), out: &out, err: &errOut, hooks: c.options.Hooks}
	if code := cmd.runGroup([]string{"resume", id, "--project", c.dir}); code != ExitRefused {
		t.Fatalf("exit %d:\n%s%s", code, out.String(), errOut.String())
	}
	said := errOut.String()
	warning, refusal := strings.Index(said, "volume rm aaa"), strings.Index(said, "the container does not stop")
	if warning < 0 || refusal < 0 || warning > refusal || strings.Count(said, "volume rm aaa") != 1 {
		t.Errorf("want the volume once, before the refusal:\n%s", said)
	}
}
