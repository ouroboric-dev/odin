package cli

import (
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

// TestGungnirHoldsRunName proves the pinned Gungnir carries the run_name fields.
func TestGungnirHoldsRunName(t *testing.T) {
	t.Parallel()
	f := schema.Factory{RunName: &schema.RunName{Reference: schema.RunReference{Pattern: "^(B-[0-9]+)"}}}
	if f.RunName == nil || f.RunName.Reference.Pattern != "^(B-[0-9]+)" {
		t.Fatalf("run_name not held: %+v", f.RunName)
	}
	ref, title, name := "B-1", "a title", "B-1 a title"
	e := schema.RunListEntry{Reference: &ref, Title: &title, Name: &name}
	if *e.Reference != ref || *e.Title != title || *e.Name != name {
		t.Fatalf("run list entry fields not held: %+v", e)
	}
}
