package cli

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/run"
)

// What a made-up OpenCode prints: a session that submitted its output, with a cost of the program's own that must be in
// no sum.
const openCodeDone = `{"type":"step_start","timestamp":1,"sessionID":"ses_1","part":{"id":"p","type":"step-start"}}
{"type":"tool_use","timestamp":1,"sessionID":"ses_1","part":{"id":"p","type":"tool","callID":"c1","tool":"ygg_submit","state":{"status":"completed","input":{"output":{"summary":"done"}},"output":"accepted: the document is a valid ygg.implement/v1","metadata":{},"time":{"start":1,"end":2}}}}
{"type":"step_finish","timestamp":2,"sessionID":"ses_1","part":{"id":"p","reason":"stop","type":"step-finish","tokens":{"total":12,"input":7,"output":5,"reasoning":0,"cache":{"write":0,"read":0}},"cost":99}}
`

// A run whose whole cost came from the gateway ends, and every reader of its record shows it. The run view has a contract
// of its own, which refuses a mark of run.json that it does not know.
func TestEveryReaderShowsARunThatOnlyTheGatewayBilled(t *testing.T) {
	t.Parallel()
	cost := 0.25
	for name, c := range map[string]struct {
		endpoint string
		spent    gateway.Spent
		want     string // the cost of the session and of the small request before it
	}{
		// At $1000 for a million tokens: 100 in and 50 out.
		"a server of one's own": {"  home: { url: 'http://127.0.0.1:1/v1', paid: true, models: { glimmer: { context: 32768, output: 4096, price: { input: 1000, output: 1000 } } } }\n",
			gateway.Spent{Tokens: &gateway.Tokens{Input: 100, Output: 50}}, "0.3000"},
		"openrouter": {"  openrouter: { models: { glimmer: { as: made-up/glimmer, context: 32768, output: 4096, price: { input: 1000, output: 1000 } } } }\n",
			gateway.Spent{Tokens: &gateway.Tokens{Input: 100, Output: 50}, Cost: &cost}, "0.5000"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newClaudeRun(t, "sonnet")
			config := r.options.Config
			body := strings.NewReplacer("  claude: {}\n", c.endpoint, "agent: claude-code, model: sonnet", "agent: opencode, model: glimmer",
				"turns: 100 }", "turns: 100, usd: 5 }", "turns: 200 }", "turns: 200, usd: 10 }").Replace(read(t, config))
			if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := loadFactory(config)
			if err != nil {
				t.Fatal(err)
			}
			r.options.Credentials = credentials.New(cfg, []string{"OPENROUTER_API_KEY=" + gatewayToken}, io.Discard, false)
			t.Cleanup(r.options.Credentials.Close)
			r.engines.Spent = &c.spent
			r.box.Intercept = func(cmd gungnir.Cmd) (gungnir.ExecResult, bool) {
				if cmd.Argv[0] != "opencode" {
					return gungnir.ExecResult{}, false
				}
				if len(cmd.Argv) == 2 && cmd.Argv[1] == "--version" {
					_, _ = io.WriteString(cmd.Stdout, "1.0.0\n")
				} else {
					_, _ = io.WriteString(cmd.Stdout, openCodeDone)
				}
				return gungnir.ExecResult{}, true
			}
			out, shown := r.advance(context.Background(), t)
			if out.Status != run.StatusDone {
				t.Fatalf("status %s: %s", out.Status, shown)
			}
			id := runID(t, r.dir)
			s, err := run.LoadState(run.Dir(r.dir, id))
			if err != nil {
				t.Fatal(err)
			}
			if !s.Usage.CostFromGateway || s.Usage.CostUSD != s.Usage.BilledUSD {
				t.Fatalf("the gateway alone was to bill the run: %+v", s.Usage)
			}
			for _, args := range [][]string{{"view", "status", id, "--project", r.dir}, {"view", "metrics", id, "--project", r.dir},
				{"view", "metrics", id + ".." + id, "--project", r.dir}, {"view", "metrics", "--ledger", filepath.Join(run.Dir(r.dir, id), "ledger.jsonl")},
				{"run", "report", id, "--project", r.dir}} {
				code, out, errOut := ygg(t, args...)
				want := ExitDone
				if args[2] == "--ledger" {
					want = ExitFailed // it holds no finding that was repaired
				}
				if args[1] == "report" {
					out += read(t, filepath.Join(run.Dir(r.dir, id), "report.md"))
				}
				if code != want || errOut != "" || !strings.Contains(out, "$"+c.want) {
					t.Errorf("%v: exit %d, want $%s in it:\n%s%s", args, code, c.want, out, errOut)
				}
			}
			address, stop := graphServing(t, "graph", "--config", config, "--project", r.dir, "--run", id)
			defer stop()
			for _, path := range []string{"api/runs", "api/run?id=" + id} {
				res, err := http.Get(address + path)
				if err != nil {
					t.Fatal(err)
				}
				b, err := io.ReadAll(res.Body)
				res.Body.Close()
				if err != nil || res.StatusCode != http.StatusOK || !strings.Contains(string(b), `"cost_usd":`+strings.TrimRight(c.want, "0")) {
					t.Errorf("%s = %d (%v), want 200 and $%s in it: %s", path, res.StatusCode, err, c.want, b)
				}
			}
		})
	}
}
