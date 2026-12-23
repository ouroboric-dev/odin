package workspace

import (
	"fmt"

	"github.com/ouroboric-dev/gungnir/schema"
)

// Unassigned is the dashboard's name for the runs of no workspace: its route unassigned/runs/ lists them, so no
// workspace may take the name.
const Unassigned = "unassigned"

// CheckName says why name cannot be a workspace of the list: the rule of schema.ValidWorkspace (lower case letters,
// digits and -, starting with a letter, at most 32 characters, never a or api), and never the reserved word
// unassigned. ygg dashboard workspace add and ygg run hold this rule; the list's reader takes unassigned, so a list that holds
// it still reads and remove can repair it.
func CheckName(name string) error {
	if name == Unassigned {
		return fmt.Errorf("%q is a reserved word, not a workspace name: the dashboard lists the runs of no workspace under it", name)
	}
	if !schema.ValidWorkspace(name) {
		return fmt.Errorf("%q is not a workspace name: lower case letters, digits and -, starting with a letter, 32 characters at most, and never a or api", name)
	}
	return nil
}
