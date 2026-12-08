package plan

import (
	"testing"
)

// A realm offers a leaf recipe when it has both an implementer prompt and checks; with either missing it can
// provide nothing, and the refusal says what it was asked for.
func TestARecipeProvidesOnlyWithAnImplementerAndChecks(t *testing.T) {
	full := Recipe{Realm: "helheim-go", Implementer: "prompts/implementer.md", Checks: []string{"unit"}}
	if err := full.CanProvide("repos/api"); err != nil {
		t.Errorf("CanProvide() = %v, want none: the recipe has an implementer and a check", err)
	}
	want := "the realm notes offers no leaf recipe, so it can't provide repos/api"
	for name, r := range map[string]Recipe{
		"no implementer": {Realm: "notes", Checks: []string{"unit"}},
		"no checks":      {Realm: "notes", Implementer: "prompts/implementer.md"},
		"neither":        {Realm: "notes"},
	} {
		if err := r.CanProvide("repos/api"); err == nil || err.Error() != want {
			t.Errorf("%s: CanProvide() = %v, want %q", name, err, want)
		}
	}
}

// The words Expand refuses a task with, when the realm of its leaf offers no leaf recipe: a run shows them, and
// the graph editor's verdict shares their first clause (graph editor spec §3.4).
func TestExpandSaysWhichTaskTheRealmCannotProvideFor(t *testing.T) {
	none := func(string) (Recipe, error) { return Recipe{Realm: "notes"}, nil }
	want := "task gallery-T001: the realm notes offers no leaf recipe, so it can't provide repos/api"
	if _, err := Expand(graph(t).Nodes[1], tasks, graph(t), none); err == nil || err.Error() != want {
		t.Errorf("Expand() = %v, want %q", err, want)
	}
}
