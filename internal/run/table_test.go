package run

import (
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

// The table says of each step who does it, where, and what a person should know of that before the run.
func TestTheTable(t *testing.T) {
	t.Parallel()
	f := placeConfig(t, "")
	rack := f.Endpoints["rack"]
	rack.Private = true
	f.Endpoints["rack"] = rack
	plan, build, look, read, note := step("plan", "claude-code", "opus", "high"), step("build", "opencode", "glimmer", ""), step("look", "pi", "glimmer", "high"),
		step("read", "pi", "qwen", ""), step("note", "scripted", "none", "")
	build.Screens, look.Screens, plan.Screens = true, true, true
	read.AtOnce = 3
	steps := []Step{plan, build, look, read, note}
	serve := &schema.Serve{Default: []string{"home", "claude"}, Steps: map[string]string{"look": "rack", "build": "openrouter"}}
	if err := place(f, "factory.yaml", "flow/site", serve, steps); err != nil {
		t.Fatal(err)
	}
	table := newTable(f, "flow/site", steps)
	var got []string
	for _, l := range table.Lines() {
		got = append(got, strings.Join(strings.Fields(l), " "))
	}
	want := []string{
		"The steps of flow/site (sizes in tokens, - where ygg knows none):",
		"STEP AGENT MODEL SERVED AT CONTEXT LONGEST ANSWER EFFORT BILLED BY USE",
		"plan claude-code opus claude - - none sent no",
		"build opencode glimmer (there: z/glimmer) openrouter 200000 65536 high yes",
		"look pi glimmer rack 16384 2048 none sent no",
		"read pi qwen home 65536 4096 none sent no",
		"note scripted none - - - - no",
		"plan: it asks for the effort high, and none is sent: no efforts are listed for opus at claude, so the server decides.",
		"build: it may get pictures, and its model reads none at openrouter. If the spec names a user interface, the run stops after the spec.",
		"look: it may get pictures, and its model reads none at rack. If the spec names a user interface, the run stops after the spec.",
		"look: it asks for the effort high, and none is sent: no efforts are listed for glimmer at rack, so the server decides.",
	}
	for i, w := range want {
		if i >= len(got) || got[i] != w {
			t.Fatalf("line %d is not %q in:\n%s", i, w, strings.Join(got, "\n"))
		}
	}
	rest := got[len(want):]
	if len(rest) != 4 || !strings.HasPrefix(rest[0], "look: the name glimmer shows no maker, ") || !strings.HasPrefix(rest[1], "read: the name qwen shows no maker, ") ||
		rest[2] != "Your config says that sessions at home, rack are not billed by use: they do not count towards a cap in dollars." ||
		rest[3] != "Your config says that rack is private: ygg cannot check that nothing sent there is kept." {
		t.Errorf("the last lines:\n%s", strings.Join(rest, "\n"))
	}

	// What a program may want to know as well: who else could serve a step, and how many of its sessions run together.
	also, atOnce := map[string][]string{"plan": nil, "build": {"home", "rack"}, "look": {"home", "openrouter"}, "read": nil, "note": nil}, map[string]int{"read": 3}
	for _, r := range table.Steps {
		if !slices.Equal(r.AlsoServedBy, also[r.Step]) || r.SessionsAtOnce != max(1, atOnce[r.Step]) {
			t.Errorf("%s: also at %q, %d at once", r.Step, r.AlsoServedBy, r.SessionsAtOnce)
		}
	}
}

// The steps of a fanout run together, and so does no other step's.
func TestHowManySessionsOfAStepRunTogether(t *testing.T) {
	t.Parallel()
	g := &schema.Graph{Nodes: []schema.Node{
		{ID: "draw", Kind: schema.KindAgent, Role: "designer", Parallel: 4},
		{ID: "work", Kind: schema.KindLoop, Role: "implementer", Reviewers: []schema.Reviewer{{Role: "a"}, {Role: "b"}}},
	}}
	var got []int
	for _, st := range stepsOf(g) {
		got = append(got, st.AtOnce)
	}
	if !slices.Equal(got, []int{4, 1, 1, 1}) {
		t.Errorf("sessions at once: %v", got)
	}
}
