package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every command of the usage text is in the README, and the architecture page names the commands and the
// node of the grader and the routing and dependency work. A new command with no line in the README fails here.
func TestTheDocsNameEveryCommand(t *testing.T) {
	t.Parallel()
	readme, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	arch, err := os.ReadFile(filepath.Join("..", "..", "docs", "architecture.md"))
	if err != nil {
		t.Fatal(err)
	}
	commands := regexp.MustCompile(`(?m)^  (ygg [a-z]+(?: bump| build)?)`).FindAllStringSubmatch(usage, -1)
	if len(commands) < 9 {
		t.Fatalf("found %d commands in the usage text, want at least 9", len(commands))
	}
	for _, m := range commands {
		if !strings.Contains(string(readme), m[1]) {
			t.Errorf("README.md does not show %q", m[1])
		}
	}
	for _, want := range []string{"ygg run grade", "ygg project deps bump", "`grade` node", "--canary", "--host", "--task", "grade_refused", "score.json", "ygg.grader",
		"REPOS.md", ".ygg/impact.json", "shrink guard", "pointer-contract", "routing_index_built", "pointer_contract_checked", "deps_bump", "memory: none",
		"ygg view metrics", "ygg bridge", "Harbor", "--watch", "ygg view board", "projects.yaml", "ygg run report", "docs/runs", "--compare", "not comparable", "ygg.factory.version", "dispute_ignored", "approval wait", "--graph", "graphs.dir", "graph pin", "ygg.run/v3", "factory layer", "snapshot/<node>/<realm>", "ygg run retry", "task_retried", "earlier/<n>/", "ygg project init", "templates/starter/"} {
		if !strings.Contains(string(arch), want) {
			t.Errorf("docs/architecture.md does not mention %q", want)
		}
	}
}

// The architecture page says what the dollar caps count.
func TestTheDocsSayWhatTheDollarCapsCount(t *testing.T) {
	t.Parallel()
	arch, err := os.ReadFile(filepath.Join("..", "..", "docs", "architecture.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(arch), "Usage.BilledUSD") {
		t.Error("docs/architecture.md does not mention Usage.BilledUSD")
	}
}

// The README shows the command tree: each command line of the usage text, and a paragraph for each new command.
func TestTheReadmeShowsTheCommandTree(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	readme := string(b)
	for _, line := range strings.Split(usage, "\n") {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "ygg ") && !strings.Contains(readme, line) {
			t.Errorf("README.md does not show the usage line %q", line)
		}
	}
	for _, want := range []string{"ygg doctor --host", "ygg doctor --gpu", "ygg doctor --models", "skipped:", "read-only", "ygg run clean", "--apply",
		"ygg models setup", "ygg models template", "ygg run report --redact", "[REDACTED]", "ygg project sync", "ygg project guardrails",
		"CONTAINER_HOST", "empty-auth.json",
		"`ygg run report <run-id>`", "`ygg project init [<umbrella>]` writes a product's starter files:", "`ygg library pin <library> [<commit>]` moves the project's pin of a library,",
		"ygg dashboard workspace keeps the operator's list of workspaces of the run dashboard,", "ygg dashboard serve serves the run dashboard on 127.0.0.1, port 8787 by default",
		"makes the work folder, and writes a factory.yaml that names the socket",
		"as ygg run clean --apply stops them, before the folder goes, since the folder is what ties a container to its run. That sweep is the one ygg run clean uses:"} {
		if !strings.Contains(readme, want) {
			t.Errorf("README.md does not mention %q", want)
		}
	}
	if regexp.MustCompile("(?s)ygg doctor[^.]*stops").MatchString(readme) {
		t.Error("README.md still says ygg doctor stops the leftovers")
	}
	for _, old := range []string{"alias of --apply", "old name goes in the next release"} {
		if strings.Contains(readme, old) {
			t.Errorf("README.md still holds %q", old)
		}
	}
	if strings.Contains(readme, "a starter `factory.yaml`") {
		t.Error("README.md still calls the factory.yaml of ygg init a starter")
	}
}

// The usage text and the README show --ledger, --config and --repair-path of metrics, and the architecture page says what --ledger skips.
func TestReadmeShowsTheLedgerAndRepairPathOfMetrics(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	readme := string(b)
	arch, err := os.ReadFile(filepath.Join("..", "..", "docs", "architecture.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"ygg view       metrics <run-id|first..last> [--json] [--repair-path] [--config <factory.yaml>] [--project <dir>]",
		"ygg view       metrics --ledger <file> [--config <factory.yaml>]",
	} {
		if !strings.Contains(usage, "\n  "+line+"\n") {
			t.Errorf("the usage text does not hold %q", line)
		}
		if !strings.Contains(readme, "\n"+line+"\n") {
			t.Errorf("README.md does not hold %q", line)
		}
	}
	for _, want := range []string{
		"`--ledger` does not verify the ledger: it reads the file's lines as they are, with no hash-chain check.",
		"no finding took the repair path",
		"a plain run id exits 0",
	} {
		if !strings.Contains(readme, want) {
			t.Errorf("README.md does not mention %q", want)
		}
	}
	for _, want := range []string{"--ledger", "no chain check", "run.json", "`repaired` count"} {
		if !strings.Contains(string(arch), want) {
			t.Errorf("docs/architecture.md does not mention %q", want)
		}
	}
}

// No document holds an old command name as a command.
func TestTheDocsHoldNoOldCommandName(t *testing.T) {
	t.Parallel()
	old := regexp.MustCompile(`ygg (starter|pin|deps bump|runs|resume|approve|reject|retry|review|grade|score|record|report|status|metrics|board|workspace)\b`)
	for _, f := range []string{"README.md", "DESIGN.md", "PRODUCT.md", filepath.Join("docs", "architecture.md")} {
		b, err := os.ReadFile(filepath.Join("..", "..", f))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range old.FindAllString(string(b), -1) {
			t.Errorf("%s holds the old name %q", f, m)
		}
	}
}

// The architecture page describes ygg backlog.
func TestTheArchitectureDescribesYggBacklog(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "architecture.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ygg backlog list", "ygg backlog get", "ygg backlog add", "ygg backlog update", "ygg backlog delete", "YGG_TRACKER_TOKEN", "trackers", "umbrella.yaml", "60"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("docs/architecture.md does not mention %q", want)
		}
	}
}

// The README and the architecture page describe `ygg run start --item`, and neither says that Odin opens or
// watches a pull request.
func TestTheDocsDescribeRunItem(t *testing.T) {
	t.Parallel()
	for _, file := range []string{"README.md", filepath.Join("docs", "architecture.md")} {
		b, err := os.ReadFile(filepath.Join("..", "..", file))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"ygg run start --item", "item.json", "tracker-pending.json", "needs you", "delivered", "ended: given up", "moves"} {
			if !strings.Contains(string(b), want) {
				t.Errorf("%s does not mention %q", file, want)
			}
		}
		for _, bad := range []string{"watches pull requests", "on a merge"} {
			if strings.Contains(string(b), bad) {
				t.Errorf("%s says %q", file, bad)
			}
		}
	}
}

func TestTheArchitectureDescribesResourceFiles(t *testing.T) {
	t.Parallel()
	arch, err := os.ReadFile(filepath.Join("..", "..", "docs", "architecture.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ygg run --resources DIR", ".factory/resources/"} {
		if !strings.Contains(string(arch), want) {
			t.Errorf("docs/architecture.md does not mention %q", want)
		}
	}
}
