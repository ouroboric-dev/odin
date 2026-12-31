package metrics

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// stepsFake is a run whose planner has another agent and model in each of its two steps, so roles lacks it. Its config
// asks for an effort that no step has.
func stepsFake(t *testing.T) *fake {
	t.Helper()
	f := setupFake(t)
	free := false
	f.State.Roles = map[string]run.RoleRecord{"implementer": {Agent: "scripted", Model: "none"}}
	f.State.Steps = map[string]run.StepRecord{
		"plan": {Role: "planner", StepChoice: schema.StepChoice{Agent: "claude-code", Model: "opus", Endpoint: "claude", EndpointModel: "opus", Paid: &free}, Remarks: []string{"a remark."}},
		"look": {Role: "planner", StepChoice: schema.StepChoice{Agent: "opencode", Model: "glimmer", Effort: "high", Endpoint: "home", EndpointModel: "glimmer-q8", Paid: &free},
			Context: 32768, Private: true},
		"build": {Role: "implementer", StepChoice: schema.StepChoice{Agent: "scripted", Model: "none"}},
	}
	return f
}

// The metrics, the record and a comparison read who does each step from run.json, and nothing of it from the config.
func TestTheMetricsReadTheChoiceByStep(t *testing.T) {
	t.Parallel()
	f := stepsFake(t)
	r := mustCollect(t, f.done())
	want := map[string]schema.StepChoice{}
	for name, st := range f.State.Steps {
		want[name] = st.StepChoice
	}
	if !reflect.DeepEqual(r.Steps, want) {
		t.Errorf("the steps are %+v, want %+v", r.Steps, want)
	}
	if doc, err := Encode(r); err != nil || !strings.Contains(string(doc), `"endpoint_model": "glimmer-q8"`) { // Encode holds it to the record's schema
		t.Errorf("Encode() = %v, and the record:\n%s", err, doc)
	}
	var b bytes.Buffer
	r.WriteText(&b)
	for _, line := range []string{"build = scripted none\n", "look = opencode glimmer at home, effort high\n", "plan = claude-code opus at claude\n"} {
		if !strings.Contains(b.String(), line) {
			t.Errorf("the report lacks %q:\n%s", line, b.String())
		}
	}
	if len(r.Warnings) != 0 {
		t.Errorf("warnings = %q", r.Warnings)
	}

	other := stepsFake(t)
	st := other.State.Steps["look"]
	st.Model = "qwen"
	other.State.Steps["look"] = st
	differ := func(a, b *Run) map[string]string {
		out := map[string]string{}
		for _, d := range Compare(a, b).Differences {
			out[d.What] = d.A + " | " + d.B
		}
		return out
	}
	got := differ(r, mustCollect(t, other.done()))
	if got["step look"] != "opencode glimmer, effort high | opencode qwen, effort high" || got["step plan"] != "" || got["role implementer"] != "" {
		t.Errorf("the differences are %q", got)
	}
	// A run of an older ygg has roles alone, so the roles are compared.
	old := setupFake(t)
	old.State.Roles["implementer"] = run.RoleRecord{Agent: "claude-code", Model: "sonnet"}
	if got := differ(r, mustCollect(t, old.done())); got["role implementer"] != "scripted none | claude-code sonnet" || got["step plan"] != "" {
		t.Errorf("the differences from an older run are %q", got)
	}
}

// The effort of a role is the one of its steps: a graph that chose for them left the config's word unused.
func TestTheReasoningOfARoleIsThatOfItsSteps(t *testing.T) {
	t.Parallel()
	f := stepsFake(t)
	st := f.State.Steps["build"]
	st.Effort = "medium"
	f.State.Steps["build"] = st
	f.State.ConfigSHA256 = strings.Repeat("0", 64) // the config changed since: nothing is read from it
	r := mustCollect(t, f.done())
	if got := r.Setup.Roles["implementer"].Reasoning; got != "medium" {
		t.Errorf("the reasoning of the implementer is %q, want medium", got)
	}
	if len(r.Warnings) != 0 {
		t.Errorf("warnings = %q", r.Warnings)
	}
}

// A role whose steps were sent two efforts has none in the setup, whichever step is read first. steps has them.
func TestARoleWithTwoEffortsHasNone(t *testing.T) {
	t.Parallel()
	for _, efforts := range [][2]string{{"high", "low"}, {"", "low"}, {"low", ""}} {
		f := stepsFake(t)
		st := f.State.Steps["build"]
		st.Effort = efforts[0]
		f.State.Steps["build"] = st
		st.Effort = efforts[1]
		f.State.Steps["again"] = st
		if got := mustCollect(t, f.done()).Setup.Roles["implementer"].Reasoning; got != "" {
			t.Errorf("with %q the reasoning of the implementer is %q, want none", efforts, got)
		}
	}
}
