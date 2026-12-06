package views

import (
	"strings"

	"github.com/ouroboric-dev/odin/internal/mdsafe"
)

// Comparison is what a UI design keeps and changes of the earlier designs of its product (change screen-model,
// spec §4.2), which Odin works out and no agent says: ui.md, the UI gate's page and file and the ui-design input of
// later sessions list it.
type Comparison struct {
	Unchanged []Earlier // the design's components whose recipe equals the earlier one
	Changed   []Earlier // the design's components whose recipe differs from the earlier one
	Replaced  []Earlier // the design's screens that replace an earlier screen
}

// Earlier is a component, by its name, or a screen, by its id, that an earlier design described, with that design's
// folder in the project. The folder's name is the project's: text to escape where it is shown.
type Earlier struct{ Name, From string }

// Listed is one list of a comparison, under the words that say what it holds.
type Listed struct {
	Label string
	Items []Earlier
}

// Lists are the three lists of c, in the order every place shows them.
func (c Comparison) Lists() []Listed {
	return []Listed{
		{"Unchanged components, whose recipe equals the earlier one:", c.Unchanged},
		{"Changed components, whose recipe differs from the earlier one:", c.Changed},
		{"Screens that replace an earlier screen:", c.Replaced},
	}
}

// ComparedNote says what the lists of a comparison are about.
const ComparedNote = "Odin compared this design with the earlier UI designs approved for this product, which may not have been built. " +
	"A folder named here is the one in the project that holds the earlier design."

// Markdown is c as ui.md, a prompt and the UI gate's file hold it, ending in a newline.
func (c Comparison) Markdown() string {
	var b strings.Builder
	b.WriteString(ComparedNote + "\n")
	for _, l := range c.Lists() {
		b.WriteString("\n" + l.Label + "\n\n")
		if len(l.Items) == 0 {
			b.WriteString("None.\n")
		}
		for _, e := range l.Items {
			b.WriteString("- " + mdsafe.Item(mdsafe.Line(e.Name)+", from "+mdsafe.Line(e.From), 2) + "\n")
		}
	}
	return b.String()
}
