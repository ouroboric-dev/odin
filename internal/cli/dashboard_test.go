package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/runindex"
	"github.com/ouroboric-dev/odin/internal/workspace"
)

// ygg dashboard serve (run-dashboard-workspaces spec §3.5, acceptance 4): one page for the machine, at an address that
// stays the same until the key is rotated.

// dashboardKey is the key in the file of the config folder cfg (YGG_HOME).
func dashboardKey(t *testing.T, cfg string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(cfg, "ygg", "dashboard.key"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

// serial: sets YGG_HOME.
func TestDashboardUrl(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("YGG_HOME", filepath.Join(cfg, "ygg"))
	code, out, e := ygg(t, "dashboard", "url")
	if code != ExitDone {
		t.Fatalf("dashboard url: exit %d, %s", code, e)
	}
	key := dashboardKey(t, cfg)
	if want := "http://127.0.0.1:8787/g/" + key + "/\n"; out != want {
		t.Errorf("dashboard url printed %q, want %q", out, want)
	}
	if _, again, _ := ygg(t, "dashboard", "url"); again != out {
		t.Errorf("a second call printed %q, want the same %q", again, out)
	}
	if _, other, _ := ygg(t, "dashboard", "url", "--port", "9123"); other != "http://127.0.0.1:9123/g/"+key+"/\n" {
		t.Errorf("--port 9123 printed %q", other)
	}
}

// serial: sets YGG_HOME.
func TestDashboardRotateKey(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("YGG_HOME", filepath.Join(cfg, "ygg"))
	_, before, _ := ygg(t, "dashboard", "url")
	code, out, e := ygg(t, "dashboard", "rotate-key")
	if code != ExitDone {
		t.Fatalf("rotate-key: exit %d, %s", code, e)
	}
	_, after, _ := ygg(t, "dashboard", "url")
	if after == before {
		t.Errorf("rotate-key left the address %q", after)
	}
	if !strings.Contains(out, strings.TrimSpace(after)) {
		t.Errorf("rotate-key printed %q, which lacks the new address %q", out, after)
	}
	if strings.Contains(out, strings.TrimSpace(before)) {
		t.Errorf("rotate-key printed the old address: %q", out)
	}
	if !strings.Contains(out, "keeps the old key until it restarts") {
		t.Errorf("rotate-key does not say a running dashboard keeps the old key: %q", out)
	}
}

// serial: sets YGG_HOME.
func TestDashboardRefusals(t *testing.T) {
	t.Setenv("YGG_HOME", filepath.Join(t.TempDir(), "ygg"))
	for _, args := range [][]string{
		{"dashboard", "bogus"},
		{"dashboard", "url", "extra"},
		{"dashboard", "--port", "-1"},
		{"dashboard", "--port", "70000"},
		{"dashboard", "url", "--port", "0"},
		{"dashboard", "rotate-key", "--port", "0"},
	} {
		if code, _, _ := ygg(t, args...); code != ExitRefused {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	t.Setenv("YGG_HOME", "")
	t.Setenv("HOME", "relative")
	if code, _, e := ygg(t, "dashboard", "url"); code != ExitRefused || !strings.Contains(e, "HOME") {
		t.Errorf("a HOME that is not absolute: exit %d, %q; want 2 naming HOME", code, e)
	}
}

// serial: sets YGG_HOME. --port 0 takes a free port, prints the address with the file's key once it serves,
// and serves the landing page, the workspace list and a workspace's runs, until it is stopped (exit 0).
func TestDashboardServes(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("YGG_HOME", filepath.Join(cfg, "ygg"))
	for _, name := range []string{"es", "other"} {
		if code, _, e := ygg(t, "dashboard", "workspace", "add", name, filepath.Join(t.TempDir(), name)); code != 0 {
			t.Fatalf("workspace add %s: %d %s", name, code, e)
		}
	}
	dir, config := project(t, "script.yaml", "")
	if code, _, e := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t), "--workspace", "es"); code != ExitStopped {
		t.Fatalf("run: exit %d, %s", code, e)
	}
	address, stop := graphServing(t, "dashboard", "serve", "--port", "0")
	if !strings.HasSuffix(address, "/g/"+dashboardKey(t, cfg)+"/") {
		t.Errorf("the address %s does not hold the file's key", address)
	}
	body := func(target string) (int, string) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(b)
	}
	if code, page := body(address); code != http.StatusOK || !strings.Contains(page, `id="workspaces"`) {
		t.Errorf("the landing page = %d: %.200s", code, page)
	}
	code, list := body(address + "api/workspaces")
	if code != http.StatusOK {
		t.Fatalf("api/workspaces = %d: %s", code, list)
	}
	l, err := schema.Decode[schema.WorkspaceList](schema.ContractWorkspaceList, []byte(list))
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(l.Workspaces); got != "[{es 0 1} {other 0 0}]" {
		t.Errorf("the workspaces are %s", got)
	}
	code, runs := body(address + "es/runs/api/runs")
	var doc struct{ Runs []struct{ ID string } }
	if code != http.StatusOK || json.Unmarshal([]byte(runs), &doc) != nil || len(doc.Runs) != 1 || doc.Runs[0].ID != runID(t, dir) {
		t.Errorf("es/runs/api/runs = %d: %s", code, runs)
	}
	code, printed := stop()
	if code != ExitDone || !strings.Contains(printed, "give it to nobody") || !strings.Contains(printed, "Ctrl-C") {
		t.Errorf("exit %d, printed:\n%s", code, printed)
	}
}

// serial: sets YGG_HOME. A port that something else holds is exit 1, with the reason.
func TestDashboardPortInUse(t *testing.T) {
	t.Setenv("YGG_HOME", filepath.Join(t.TempDir(), "ygg"))
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port
	code, out, e := ygg(t, "dashboard", "serve", "--port", fmt.Sprint(port))
	if code != ExitFailed {
		t.Errorf("exit %d, want 1", code)
	}
	if !regexp.MustCompile(fmt.Sprintf(`port %d is in use`, port)).MatchString(e) {
		t.Errorf("stderr %q does not say the port is in use", e)
	}
	if strings.Contains(out, "http://") {
		t.Errorf("it printed an address it does not serve: %q", out)
	}
}

// The dashboard's source never lists a workspace called unassigned, which a list written by hand may hold: the route
// unassigned/runs/ is the runs of no workspace, and the landing page would show the name twice.
func TestDashboardSourceDropsUnassigned(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	text := "workspaces:\n  - {name: example-studio, dir: /w/es}\n  - {name: unassigned, dir: /w/u}\n"
	if err := os.WriteFile(filepath.Join(cfg, "workspaces.yaml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	src := dashboardSource{list: workspace.OpenList(cfg), index: runindex.Open(cfg)}
	all, err := src.Workspaces()
	if err != nil || fmt.Sprint(all) != "[{example-studio /w/es}]" {
		t.Errorf("Workspaces() = %v, %v; want example-studio alone", all, err)
	}
}
