package run

import (
	"testing"

	"github.com/ouroboric-dev/gungnir"
)

// The code goes into the command that Odin put at the end of a line, and into none that the line quotes from a plan.
func TestWithCodeGoesIntoOdinsOwnCommandAlone(t *testing.T) {
	t.Parallel()
	s := &State{ID: "r1", Stop: &StopRecord{Code: "0123abcd"}}
	plain := Command("", "run approve", "r1", string(gungnir.GatePartDone))
	with := plain + " " + SeenArgs("0123abcd")
	quoted := `Wait until this is live: "run ` + plain + ` --note yes. Then look." `
	for line, want := range map[string]string{
		"Then run: " + plain:                                                 "Then run: " + with,
		quoted + "Then run: git fetch && " + plain:                           quoted + "Then run: git fetch && " + with,
		quoted + "Then run: " + plain + " --live repos/api --part repos/web": quoted + "Then run: " + with + " --live repos/api --part repos/web",
		"Run: " + Command("/work/my folder", "run approve", "r1", "part-done", "--merged", "repos/api=<commit>"): "Run: " + with + ` --merged 'repos/api=<commit>' --project '/work/my folder'`,
		// No command of Odin's ends these lines.
		quoted + "Start a new run.":     quoted + "Start a new run.",
		quoted + "Run: ygg run push r1": quoted + "Run: ygg run push r1",
		`To go on, run "` + plain + `"`: `To go on, run "` + plain + `"`,
		// Command quotes each character that a shell reads as more than itself, so none stands alone in its words.
		`Wait until this is live: "run ` + plain + ` --live repos/api"`:               `Wait until this is live: "run ` + plain + ` --live repos/api"`,
		"Run: " + plain + " --live repos/api;":                                        "Run: " + plain + " --live repos/api;",
		"Run: " + plain + ` --live repos\api`:                                         "Run: " + plain + ` --live repos\api`,
		"Run: " + Command("", "run approve", "r1", "part-done", "--live", `it's a\b`): "Run: " + with + ` --live 'it'\''s a'\\'b'`,
	} {
		if got := s.WithCode(line); got != want {
			t.Errorf("WithCode(%q) =\n%q, want\n%q", line, got, want)
		}
	}
}
