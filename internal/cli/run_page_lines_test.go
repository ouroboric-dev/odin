package cli

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/nodetest"
	"github.com/ouroboric-dev/odin/internal/runview"
)

// takeApart prints what the page's script makes of each line that it gets.
const takeApart = `
const vm = require("vm"), ctx = {};
vm.createContext(ctx);
vm.runInContext(require("fs").readFileSync(process.argv[1], "utf8") + "\nthis.R = YggRun;", ctx);
console.log(JSON.stringify(JSON.parse(process.argv[2]).map(ctx.R.step)));
`

// The run page takes each line of a wait apart into what it says and the command at its end. It is held here to the lines that ygg writes.
func TestTheRunPageHasTheCommandOfEachLine(t *testing.T) {
	t.Parallel()
	node := nodetest.Node(t)
	dir, id, runDir, _ := waitsBeforeAPart(t, `The page is up. Then run: "nothing".`)
	commands := 0
	for _, when := range []string{"before the first look", "after a look that found no merge"} {
		v, err := runview.Build(runDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(v.Parts) != 2 || len(v.Parts[1].Lines) == 0 {
			t.Fatalf("%s: the view has the parts %+v", when, v.Parts)
		}
		lines := v.Parts[1].Lines
		b, err := json.Marshal(lines)
		if err != nil {
			t.Fatal(err)
		}
		out, err := exec.CommandContext(t.Context(), node, "-e", takeApart, "../graphserve/runpage/run.js", string(b)).CombinedOutput()
		if err != nil {
			t.Fatalf("node: %v\n%s", err, out)
		}
		var steps []struct {
			Repository, Text, Command string
			Shell                     bool
		}
		if err := json.Unmarshal(out, &steps); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		for i, s := range steps {
			whole := `"` + s.Repository + `": ` + s.Text
			if s.Command != "" {
				whole += " " + s.Command
				commands++
			}
			if !strings.EqualFold(whole, lines[i]) {
				t.Errorf("%s: the page has\n%s\nof the line\n%s", when, whole, lines[i])
			}
			if s.Command != "" && (!s.Shell || !strings.HasPrefix(s.Command, "ygg run ") && !strings.HasPrefix(s.Command, "git -C ")) {
				t.Errorf("%s: %q is taken for a command (%v)", when, s.Command, s.Shell)
			}
		}
		if code, out, errOut := ygg(t, "run", "approve", id, "part-done", "--project", dir); code != ExitStopped {
			t.Fatalf("approve: exit %d:\n%s%s", code, out, errOut)
		}
	}
	if commands < 4 {
		t.Errorf("%d commands: the test no longer sees them", commands)
	}
}
