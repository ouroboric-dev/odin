package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/backlog"
)

// itemProject is a project with the tracker block and the factory.yaml entry of backlogSetup, over the toy realm.
func itemProject(t *testing.T, answers map[string]string) (dir, config string) {
	t.Helper()
	cmd, _ := fakeAdapter(t, answers)
	dir, config = project(t, "script.yaml", "")
	um := filepath.Join(dir, "umbrella.yaml")
	b, err := os.ReadFile(um)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(um, append(b, []byte(strings.TrimPrefix(backlogUmbrella, "owner: acme\nvisibility: private\n"))...), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "umbrella.yaml"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "tracker"}} {
		c := exec.Command("git", args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	cf, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	extra := "trackers:\n  - project: " + backlog.MatchKey(context.Background(), dir) + "\n    kind: command\n    command: " + cmd +
		"\n    scope: acme/shop\n    url: https://tracker.example\n    token_env: MY_TOKEN\n"
	if err := os.WriteFile(config, append([]byte(extra), cf...), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, config
}

func runItem(t *testing.T, args ...string) (code int, out, errOut string) {
	t.Helper()
	var o, e bytes.Buffer
	c := &command{ctx: context.Background(), in: strings.NewReader(""), out: &o, err: &e,
		environ: func() []string {
			return []string{"PATH=" + os.Getenv("PATH"), "MY_TOKEN=fake-token-123", "OTHER_SECRET=x"}
		}}
	code = c.runGroup(args)
	return code, o.String(), e.String()
}

func TestRunStartItemReady(t *testing.T) {
	t.Parallel()
	dir, config := itemProject(t, map[string]string{"describe": describeGithub,
		"get": `{"version":1,"op":"get","item":` + item("B-7", "todo", "Add login") + `}`})
	code, out, errOut := runItem(t, "start", "--project", dir, "--config", config, "--graph", toyRealm(t), "--mode", "step-by-step", "--item", "B-7")
	if code != ExitStopped {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	id := runID(t, dir)
	runDir := filepath.Join(dir, ".factory", "runs", id)
	raw, err := os.ReadFile(filepath.Join(runDir, "item.json"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	hash := hex.EncodeToString(sum[:])
	ledger, err := os.ReadFile(filepath.Join(runDir, "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ledger), "; item: B-7 sha256:"+hash+`"`) {
		t.Errorf("the run_started note does not end with the item and %s:\n%s", hash, ledger)
	}
	var st map[string]any
	b, err := os.ReadFile(filepath.Join(runDir, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &st); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"reference": "B-7", "title": "Add login", "item": "B-7", "item_sha256": hash, "item_state": "todo"}
	for k, v := range want {
		if st[k] != v {
			t.Errorf("run.json %s = %v, want %s", k, st[k], v)
		}
	}
	if r, _ := st["item_revision"].(string); !strings.HasPrefix(r, "sha256:") {
		t.Errorf("item_revision = %q", r)
	}
	var it map[string]any
	if err := json.Unmarshal(raw, &it); err != nil || it["stage"] != "ready" {
		t.Errorf("item.json has no stage ready: %v %s", err, raw)
	}
	_, shown, _ := ygg(t, "view", "status", id, "--project", dir)
	if !strings.Contains(shown, "B-7 Add login") {
		t.Errorf("view status does not show the run as B-7 Add login:\n%s", shown)
	}
	filepath.WalkDir(runDir, func(p string, d os.DirEntry, err error) error { //nolint:errcheck // a file that cannot be read is skipped
		if err != nil || d.IsDir() {
			return nil
		}
		if c, err := os.ReadFile(p); err == nil && strings.Contains(string(c), "fake-token-123") {
			t.Errorf("the token is in %s", p)
		}
		return nil
	})
	if strings.Contains(out+errOut, "fake-token-123") {
		t.Error("the token is in an output stream")
	}
}

func TestRunStartItemRefused(t *testing.T) {
	t.Parallel()
	desc := map[string]string{"describe": describeGithub}
	get := func(it string) map[string]string {
		return map[string]string{"describe": describeGithub, "get": `{"version":1,"op":"get","item":` + it + `}`}
	}
	cases := []struct {
		name    string
		answers map[string]string
		item    string
		noBlock bool
		want    string
	}{
		{"an active item", get(item("B-7", "doing", "Add login")), "B-7", false, "item B-7 is in stage active, not ready"},
		{"an unreachable tracker", map[string]string{"describe": describeGithub,
			"get": `{"version":1,"op":"get","error":{"kind":"unreachable","message":"down"}}`}, "B-7", false, "item B-7: the tracker answered unreachable"},
		{"no tracker block", desc, "B-7", true, "tracker"},
		{"a key runname refuses", get(item("B/7", "todo", "Add login")), "B/7", false, "B/7"},
		{"an empty key", desc, "", false, "--item"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, config := itemProject(t, tc.answers)
			if tc.noBlock {
				if out, err := exec.Command("git", "-C", dir, "rm", "-q", "-f", "umbrella.yaml").CombinedOutput(); err != nil {
					t.Fatalf("%v\n%s", err, out)
				}
				if err := os.WriteFile(filepath.Join(dir, "umbrella.yaml"), []byte("owner: acme\nvisibility: private\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			code, out, errOut := runItem(t, "start", "--project", dir, "--config", config, "--graph", toyRealm(t), "--mode", "step-by-step", "--item", tc.item)
			if code != ExitRefused {
				t.Fatalf("exit %d, want %d:\n%s%s", code, ExitRefused, out, errOut)
			}
			if !strings.Contains(errOut, tc.want) {
				t.Errorf("standard error %q lacks %q", errOut, tc.want)
			}
			if strings.Contains(out+errOut, "fake-token-123") {
				t.Error("the token is in an output stream")
			}
			if entries, _ := os.ReadDir(filepath.Join(dir, ".factory", "runs")); len(entries) != 0 {
				t.Errorf("a refusal left %d run folders", len(entries))
			}
		})
	}
}
