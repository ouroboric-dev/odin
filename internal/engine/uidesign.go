package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/design"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/uipage"
)

// The UI design stage (spec §4.2): a scratch agent that runs only when the spec names a leaf of a UI realm, reads the
// run's design input and returns the screens, their prototypes and the product's own components (ygg.ui/v1).

// noUIRealm is why a node with when: ui-realm did not run.
const noUIRealm = "the spec names no leaf of a UI realm"

// notLastTask is why a node with when: last-task did not run.
const notLastTask = "the task is not the last of its leaf"

// meetsCondition reports whether node n is to run. A node with when: ui-realm runs when the spec among its inputs
// names a leaf whose realm says it has a user interface (spec §9.4); such a run needs a design input, and one without
// is stopped here, before the session, as init would stop it later. A node that is not to run is recorded as skipped,
// with no output: what publishes it is skipped too, and a session that reads it is told there is none.
func meetsCondition(r *run.Run, n schema.Node) (bool, error) {
	if n.When == schema.WhenLastTask {
		if n.Task == "" {
			return false, &nodeFailure{fmt.Errorf("node %s runs only for the last task of its leaf, and names no task", n.ID)}
		}
		var last *schema.FeatureRecord
		found := false
		for i := range r.State.Features {
			if r.State.Features[i].Slug() == n.Task {
				found = true
			}
			if r.State.Features[i].Layer == n.Repo {
				last = &r.State.Features[i]
			}
		}
		if !found {
			return false, &nodeFailure{fmt.Errorf("node %s runs only for the last task of its leaf, and the task %s is not among the run's tasks", n.ID, n.Task)}
		}
		if last == nil || last.Slug() != n.Task {
			return false, skip(r, n, notLastTask)
		}
		return true, nil
	}
	if n.When != schema.WhenUIRealm {
		return true, nil
	}
	i := slices.IndexFunc(n.Input, func(in string) bool { return schema.Contract(r.State.Outputs[in].Contract) == schema.ContractSpec })
	if i < 0 {
		return false, &nodeFailure{fmt.Errorf("node %s runs for a UI realm only, and none of its inputs holds the spec that names the leaves", n.ID)}
	}
	spec, err := loadOutput[schema.Spec](r, n.Input[i])
	if err != nil {
		return false, &nodeFailure{err}
	}
	if spec.Blocked != nil {
		return false, &nodeFailure{fmt.Errorf("node %s can't tell the leaves: %s is blocked: %s", n.ID, n.Input[i], spec.Blocked.Reason)}
	}
	ui, set, err := namesUIRealm(r, &spec.Leaves)
	if err != nil {
		return false, &nodeFailure{err}
	}
	if !ui {
		delete(r.State.Outputs, n.ID) // a design of an earlier spec of this run no longer holds
		return false, skip(r, n, noUIRealm)
	}
	if err := checkDesign(r, set, &spec.Leaves); err != nil {
		return false, &nodeFailure{err}
	}
	if err := checkScreenReaders(r); err != nil {
		return false, &nodeFailure{err}
	}
	return true, nil
}

// namesUIRealm reports whether leaves names a leaf whose realm says it has a user interface, and returns the realms
// they are planned with.
func namesUIRealm(r *run.Run, leaves *schema.Leaves) (bool, *realm.Set, error) {
	uis, set, err := uiRealmsOf(r, leaves)
	return len(uis) > 0, set, err
}

// uiRealmsOf are the realms of the leaves of leaves that say they have a user interface, in the order of the leaves'
// paths, each once, and the realms the leaves are planned with.
func uiRealmsOf(r *run.Run, leaves *schema.Leaves) ([]*realm.Realm, *realm.Set, error) {
	set, _, _, err := planLeafRealms(r, leaves)
	if err != nil {
		return nil, nil, err
	}
	var uis []*realm.Realm
	for _, p := range leaves.Paths() {
		rl := set.Realms[leaves.Leaves[p].Realm]
		if rl.Pack.Leaf != nil && rl.Pack.Leaf.UI && !slices.Contains(uis, rl) {
			uis = append(uis, rl)
		}
	}
	return uis, set, nil
}

// knownToSkip says whether the run knows by now that node n, which is still ahead, will not run for its condition. It errs
// on the side of a node that runs: what cannot be told yet, the node itself says when its turn comes.
func knownToSkip(r *run.Run, n schema.Node) bool {
	nodes := r.Nodes()
	if n.Kind == schema.KindFanout && n.Over != n.ID {
		i := indexOf(nodes, n.Over)
		return i >= 0 && (i < r.State.Position && skipped(r, n.Over) || i >= r.State.Position && knownToSkip(r, nodes[i]))
	}
	if n.When != schema.WhenUIRealm {
		return false
	}
	i := slices.IndexFunc(n.Input, func(in string) bool { return schema.Contract(r.State.Outputs[in].Contract) == schema.ContractSpec })
	// A spec that is written again can name other leaves.
	return i >= 0 && indexOf(nodes, n.Input[i]) < r.State.Position && namesNoUIRealm(r, n.Input[i])
}

// namesNoUIRealm says whether the spec that node kept names no leaf of a UI realm. An error stops the run at the node that
// reads it, so it counts as no here.
func namesNoUIRealm(r *run.Run, node string) bool {
	spec, err := loadOutput[schema.Spec](r, node)
	if err != nil {
		return false
	}
	ui, _, err := namesUIRealm(r, &spec.Leaves)
	return err == nil && !ui
}

// skip records that node n did not run, and why.
func skip(r *run.Run, n schema.Node, why string) error {
	r.State.Summaries[n.ID] = "skipped: " + why
	delete(r.State.Reasons, n.ID)
	delete(r.State.Refusals, n.ID)
	return r.Log(gungnir.Event{Name: gungnir.EventNodeFinished, Node: n.ID, Result: r.State.Summaries[n.ID]})
}

// skipped reports whether node id, which comes before the run's position, did not run for its condition.
func skipped(r *run.Run, id string) bool {
	_, kept := r.State.Outputs[id]
	return !kept && slices.ContainsFunc(r.Nodes(), func(n schema.Node) bool {
		// A fanout runs for the condition of the node it fans out over (change ui-design-per-screen).
		return n.ID == id && (n.When != "" || n.Kind == schema.KindFanout && n.Over != id && skipped(r, n.Over))
	})
}

// designFolder is where a scratch session finds the run's design input, in its workspace, as a UI leaf holds it.
const designFolder = designCopy

// designInputBody is the section of the design_input source: where the copy is in the workspace, and what a design
// built from it may name. The lists are the ones Odin's check reads from the same input (uipage.Check): the classes,
// the layout classes and the gap steps of its stylesheet, the company's button variant, and the pictures.
func designInputBody(r *run.Run) (string, error) {
	in := r.Setup.Design
	raw, _ := in.File("tokens.json")
	var tokens struct {
		Components json.RawMessage `json:"components"`
	}
	if err := json.Unmarshal(raw, &tokens); err != nil {
		return "", fmt.Errorf("the design input's tokens.json: %w", err)
	}
	var variants any
	if err := json.Unmarshal(tokens.Components, &variants); err != nil {
		return "", fmt.Errorf("the design input's tokens.json: components: %w", err)
	}
	block, err := jsonBlock(variants)
	if err != nil {
		return "", err
	}
	classes := in.Classes()
	// components.css alone holds the layout classes and the steps of data-gap, and tokens.json names the button.
	css, _ := in.File("reference/components.css")
	baseClasses := design.Classes(css)
	var layout []string
	for _, c := range schema.LayoutClasses() {
		if slices.Contains(baseClasses, c) {
			layout = append(layout, "`"+c+"`")
		}
	}
	laidOut := "The layout classes: " + strings.Join(layout, ", ") + "."
	if steps := in.GapSteps(); len(steps) > 0 {
		laidOut += " `data-gap` takes a step of the spacing scale: " + strings.Join(steps, ", ") + "."
	}
	button := ""
	switch variant := in.PrimaryButton(); variant {
	case "": // the input names none: the check does not count the buttons
	case "outlined":
		button = "\nThe company's button is `outlined`, and so is every other button.\n"
	default:
		button = "\nThe company's button is `" + variant + "`: every other button is `outlined`.\n"
	}
	for i, c := range classes {
		classes[i] = "`" + c + "`"
	}
	further, classesOf := "", "components.css"
	for _, p := range in.Stylesheets() {
		further += "- " + designFolder + "/" + p + ": further base components of the company, which a prototype may use beside components.css. Read it whole.\n"
	}
	if further != "" {
		classesOf = "components.css and of the further stylesheets"
	}
	return "The company's design system is in your workspace, in " + designFolder + "/. It is a copy: Odin checks your answer against the original.\n\n" +
		"- " + designFolder + "/tokens.json: the design system.\n" +
		"- " + designFolder + "/tokens.css: its custom properties, in light and dark.\n" +
		"- " + designFolder + "/reference/components.css: the base components, in every variant and state. Read it whole.\n" + further +
		"- " + designFolder + "/reference/playground.html and " + designFolder + "/reference/screenshots/, where the input holds them: how they look.\n" +
		"- " + designFolder + "/fonts.css and " + designFolder + "/logo/: the faces and the logo.\n\n" +
		"### Component variants\n\nThe variant the company chose for each base component:\n\n" + block + button +
		"\n### Tokens\n\nThe custom properties a recipe may name:\n\n" + strings.Join(uipage.Tokens(in), ", ") + "\n" +
		"\n### Classes\n\nThe classes of " + classesOf + ", the only ones a prototype may use:\n\n" + strings.Join(classes, ", ") + "\n" +
		"\n### Layout\n\n" + laidOut + "\n" +
		"\n### Pictures\n\nThe only pictures a prototype may show: " + strings.Join(uipage.Pictures(in), ", ") +
		". Odin's page shows the logo of the mode: do not name a -dark file. placeholder.svg stands for a picture a user will bring.\n", nil
}

// uiForPrompt is the UI design a session reads, with each screen's prototype named by its page in place of its
// markup: where ui.md was published, or beside ui.md when it was not.
func uiForPrompt(r *run.Run, node string) (schema.UI, error) {
	u, err := loadOutput[schema.UI](r, node)
	if err != nil {
		return u, err
	}
	dir := ""
	if view := r.State.Outputs[node].View; view != "" {
		dir = path.Dir(view)
	}
	for i, s := range u.Screens {
		u.Screens[i].Prototype = path.Join(dir, prototypes, s.ID+".html")
		u.Screens[i].States = slices.Clone(s.States)
		for j, st := range s.States {
			u.Screens[i].States[j].Prototype = path.Join(dir, prototypes, uipage.StatePage(s.ID, st.ID))
		}
	}
	return u, nil
}

// failuresOnly is u as the session that writes the plan reads it (spec §4.2): each screen with its failure states, and
// none of the states of the design only, which no task builds from a requirement.
func failuresOnly(u schema.UI) schema.UI {
	u.Screens = slices.Clone(u.Screens)
	for i, s := range u.Screens {
		u.Screens[i].States = slices.DeleteFunc(slices.Clone(s.States), func(st schema.State) bool { return !st.IsFailure() })
	}
	return u
}

// prototypes is the folder of a published UI design that holds its pages, beside ui.md.
const prototypes = "ui"

// publishUI is the publication of a UI design: its JSON, ui.md, and the folder of its prototype pages with what they
// load, under 2-engineering/ui/<date>-<slug>.
func publishUI(r *run.Run, n schema.Node, date string) ([]document, string, error) {
	u, raw, err := loadOutputBytes[schema.UI](r, n.From)
	if err != nil {
		return nil, "", err
	}
	base := path.Join(n.To, "2-engineering", "ui", date+"-"+u.Slug)
	view := path.Join(base, "ui.md")
	files, err := uiDocuments(r, n.From, u, front(r, n, u.Title+" UI design", date, view))
	if err != nil {
		return nil, "", err
	}
	docs := []document{{path.Join(base, "ui.json"), raw}}
	for _, f := range files {
		docs = append(docs, document{path.Join(base, f.path), f.data})
	}
	return docs, view, nil
}

// verifyUI holds a UI design to the run's design input, beyond what its contract says: the session is asked once more
// for one that leaves it.
func verifyUI(r *run.Run) func([]byte, bool) error {
	return func(raw []byte, _ bool) error {
		u, err := schema.Decode[schema.UI](schema.ContractUI, raw)
		if err != nil || u.Blocked != nil {
			return err
		}
		return uipage.Check(u, r.Setup.Design)
	}
}

// verifyOutline holds the shells of the outline of node n to the run's design input (spec §4.2), before any screen
// session starts. First the static check: the contract's check reads a shell without the classes, the gap steps and
// the button variant, which only the design input holds. An outline with a shell the design input refuses goes back
// to its session once, with the reasons, as one that fails its check does, and a second one fails the node.
//
// Then the measured check: each shell is drawn alone and measured (measureOutlineShells in fanout_shells.go). A
// fault goes back to the session on the same path, with what was measured. A shell that still has one on the second
// answer does not fail the node: the outline is kept, with the shell's open findings.
func verifyOutline(ctx context.Context, r *run.Run, n schema.Node) func([]byte, bool) error {
	return func(raw []byte, again bool) error {
		o, err := schema.Decode[schema.UIOutline](schema.ContractUIOutline, raw)
		if err != nil || o.Blocked != nil {
			return err
		}
		if err := checkShells(r, o); err != nil {
			return err
		}
		return measureOutlineShells(ctx, r, n, o, again)
	}
}

// checkShells refuses an outline whose shells the run's design input refuses (uipage.ShellProblems). A run with no
// design input has nothing to read them with: the join stops it.
func checkShells(r *run.Run, o schema.UIOutline) error {
	if r.Setup.Design == nil {
		return nil
	}
	ids := make([]string, len(o.Screens))
	for i, s := range o.Screens {
		ids[i] = s.ID
	}
	if problems := uipage.ShellProblems(o.Shells, ids, r.Setup.Design); len(problems) > 0 {
		return &schema.ValidationError{Contract: schema.ContractUIOutline, Errors: problems[:min(len(problems), 50)]}
	}
	return nil
}
