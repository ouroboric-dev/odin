package sandboxfake

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gleipnir/checks"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/programtest"
)

// A typed check writes its result to the sandbox's own /tmp. The fake gives each sandbox a result of its own and
// never the host's /tmp, so tests that run at once can't read each other's results.
func TestATypedCheckGetsAResultOfItsSandboxsOwn(t *testing.T) {
	fake := &Sandbox{}
	ctx := context.Background()
	up := func(leaf string) gungnir.Runner {
		env, err := fake.Up(ctx, gungnir.SandboxSpec{Name: leaf, Run: "r", Leaf: filepath.Join(t.TempDir(), leaf)})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(env.Workdir, 0o755); err != nil {
			t.Fatal(err)
		}
		return runner{fake, env}
	}
	a, b := up("a"), up("b")
	write := `printf '{"check":"unit","passed":true,"exit_code":0,"timed_out":false,"duration_ms":1,"passed_tests":["TestA"]}' > "$YGG_CHECK_RESULT"`
	res, err := checks.Run(ctx, a, checks.Spec{Name: "unit", Argv: []string{"sh", "-c", write}, Timeout: time.Minute, Typed: true}, filepath.Join(t.TempDir(), "a.log"))
	if err != nil || res.TypedErr != nil || res.Typed == nil || len(res.PassedTests()) != 1 {
		t.Fatalf("the typed check in a = %+v, %v; want its result read back", res, err)
	}
	if _, err := os.Stat(checks.ResultPath); err == nil {
		t.Errorf("the fake wrote the host's %s", checks.ResultPath)
	}
	res, err = checks.Run(ctx, b, checks.Spec{Name: "unit", Argv: []string{"true"}, Timeout: time.Minute, Typed: true}, filepath.Join(t.TempDir(), "b.log"))
	if err != nil || res.Typed != nil || res.TypedErr == nil {
		t.Errorf("the typed check in b = %+v, %v; it wrote no result, and must not read a's", res, err)
	}
	res, err = checks.Run(ctx, a, checks.Spec{Name: "unit", Argv: []string{"true"}, Timeout: time.Minute, Typed: true}, filepath.Join(t.TempDir(), "a2.log"))
	if err != nil || res.Typed != nil || res.TypedErr == nil {
		t.Errorf("the second typed check in a = %+v, %v; the result of the one before is removed first", res, err)
	}
}

type runner struct {
	s   *Sandbox
	env gungnir.Env
}

func (r runner) Run(ctx context.Context, c gungnir.Cmd) (gungnir.ExecResult, error) {
	return r.s.Exec(ctx, r.env, c)
}

// A fake told to need the leaf refuses a sandbox whose folder is not there, as an engine that makes no missing mount
// source does; the fake's default starts on any path.
func TestAFakeThatNeedsTheLeafRefusesAFolderThatIsNotThere(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	missing := gungnir.SandboxSpec{Name: "scratch/a", Run: "r", Leaf: filepath.Join(dir, "a")}
	file := gungnir.SandboxSpec{Name: "scratch/b", Run: "r", Leaf: filepath.Join(dir, "b")}
	if err := os.WriteFile(file.Leaf, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := (&Sandbox{}).Up(ctx, missing); err != nil {
		t.Errorf("the default fake refuses a missing folder: %v", err)
	}
	fake := &Sandbox{NeedLeaf: true}
	for _, spec := range []gungnir.SandboxSpec{missing, file} {
		if _, err := fake.Up(ctx, spec); err == nil || !strings.Contains(err.Error(), spec.Leaf) {
			t.Errorf("Up(%s) = %v; want an error that names the folder", spec.Leaf, err)
		}
	}
	if len(fake.Ups) != 0 {
		t.Errorf("a refused sandbox is recorded as up: %+v", fake.Ups)
	}
	if err := os.Mkdir(missing.Leaf, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := fake.Up(ctx, missing); err != nil || len(fake.Ups) != 1 {
		t.Errorf("Up() = %v, %d up; want the sandbox of a folder that is there", err, len(fake.Ups))
	}
}

// A stand-in starts a program of the test and none of the machine's, whose user can have an agent of that name with an
// account, and what it starts has a home of its own and nothing of the environment.
func TestNoProgramOfTheMachineIsStarted(t *testing.T) {
	folder := t.TempDir()
	tests, bin, reached := filepath.Join(folder, "tests"), filepath.Join(folder, "machine"), filepath.Join(folder, "reached")
	own := filepath.Join(tests, "own")
	for _, dir := range []string{own, bin} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	programtest.Write(t, filepath.Join(bin, "opencode"), "#!/bin/sh\necho reached >"+reached+"\n")
	programtest.Write(t, filepath.Join(own, "mine"), "#!/bin/sh\necho \"$HOME\"; env\n")
	t.Setenv("TMPDIR", tests)
	t.Setenv("PATH", own+":"+bin+":"+os.Getenv("PATH"))
	t.Setenv("HOME", "/made/up/home")
	t.Setenv("MADE_UP_KEY", "made-up-secret")
	r := runner{&Sandbox{}, gungnir.Env{Workdir: folder}}
	for _, argv := range [][]string{{"opencode"}, {filepath.Join(bin, "opencode")}, {"machine/opencode"}, {"podman", "ps"}, {"/usr/bin/made-up"}} {
		if _, err := r.Run(context.Background(), gungnir.Cmd{Argv: argv}); err == nil || !strings.Contains(err.Error(), argv[0]+" is no program of the test") {
			t.Errorf("%q: %v", argv, err)
		}
	}
	if res, err := r.Run(context.Background(), gungnir.Cmd{Argv: []string{"sh", "-c", "opencode"}}); err != nil || res.ExitCode != 127 {
		t.Errorf("in a shell: exit %d, %v", res.ExitCode, err)
	}
	if _, err := os.Stat(reached); err == nil {
		t.Error("the machine's program was started")
	}
	for _, argv := range [][]string{{"mine"}, {filepath.Join(own, "mine")}, {"tests/own/mine"}, {"/bin/sh", "-c", "mine"}} {
		var out strings.Builder
		if res, err := r.Run(context.Background(), gungnir.Cmd{Argv: argv, Stdout: &out}); err != nil || res.ExitCode != 0 {
			t.Errorf("%q: exit %d, %v", argv, res.ExitCode, err)
		}
		if home, _, _ := strings.Cut(out.String(), "\n"); !strings.HasPrefix(home, tests+"/") {
			t.Errorf("%q has the home %q", argv, home)
		}
		for _, no := range []string{"/made/up/home", "made-up-secret", bin} {
			if strings.Contains(out.String(), no) {
				t.Errorf("%q is told %s", argv, no)
			}
		}
	}
	if left, err := os.ReadDir(tests); err != nil || len(left) != 1 {
		t.Errorf("the folder of the tests has %v, %v", left, err)
	}
}
