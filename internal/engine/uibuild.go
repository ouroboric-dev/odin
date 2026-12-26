package engine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/design"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/uipage"
	"github.com/ouroboric-dev/odin/internal/views"
)

// The UI design in the sessions that build from it (spec §9.4, §9.5). It is published into the project, which no
// agent mounts (spec §3.3), so a session in a UI leaf is given a copy in its leaf: ui.md and the prototype pages,
// written by Odin for that session from the output it kept, in the leaf's input folder, which no checkpoint commits
// and which Odin removes after the session. The approved design itself stays in the project: whatever a session
// does to its copy goes with the copy.

// noUILeaf is the section of a UI design in a session of a leaf that has no user interface.
const noUILeaf = "None: this leaf's realm has no user interface, so there is no UI design to read here.\n"

// sessionInput is the body of the section of input name for session who of node n. A UI design read by a session
// in a leaf is written into files, the session's input folder, and so are the prototypes of the earlier designs and
// the feature files of the task's scenarios; every other input is as inputBody renders it.
func sessionInput(r *run.Run, n schema.Node, who, name string, extra map[string]string, files *inputFolder) (string, error) {
	switch name {
	case schema.SourceEarlierUI:
		if schema.Contract(n.Output) == schema.ContractUIScreen {
			return screenEarlierBody(r, n, who, extra, files)
		}
		return earlierBody(r, files)
	case schema.SourceScreens:
		return screensBody(r, n, who, extra, files)
	case schema.SourceAPIContract:
		return apiContractBody(who, extra, files)
	case schema.SourceMergedFiles:
		return mergedFilesBody(who, extra, files)
	case schema.SourceScenarios:
		return scenariosInput(r, n, who, files)
	}
	ref, kept := r.State.Outputs[name]
	_, inLeaf := r.State.Leaves[n.Repo]
	if n.Scratch || !inLeaf || !kept || schema.Contract(ref.Contract) != schema.ContractUI {
		return inputBody(r, n, who, name, extra)
	}
	rl, err := r.Setup.NodeRealm(n)
	if err != nil {
		return "", &nodeFailure{err}
	}
	if rl.Pack.Leaf == nil || !rl.Pack.Leaf.UI {
		return noUILeaf, nil
	}
	body, err := leafUIDesign(r, name, files)
	if err != nil {
		return "", &nodeFailure{fmt.Errorf("node %s needs %s: %w", who, name, err)}
	}
	return body, nil
}

// leafUIDesign writes the UI design of node into files and returns the section that says where it is, then the
// design's own fields, with each screen's prototype named by its page in the leaf.
func leafUIDesign(r *run.Run, node string, files *inputFolder) (string, error) {
	u, err := loadOutput[schema.UI](r, node)
	if err != nil {
		return "", err
	}
	if u.Blocked != nil {
		return "", fmt.Errorf("the UI design is blocked: %s", u.Blocked.Reason)
	}
	// The date of the publication is in the name of its folder.
	view, date := r.State.Outputs[node].View, dateOf(r.Setup)
	if folder := path.Base(path.Dir(view)); view != "" && len(folder) > len(date) {
		date = folder[:len(date)]
	}
	docs, err := uiDocuments(r, node, u, views.Front{Title: u.Title + " UI design", Date: date, Related: []string{}})
	if err != nil {
		return "", err
	}
	at, err := files.writeFolder(node, docs)
	if err != nil {
		return "", err
	}
	var pages []string
	for i, s := range u.Screens {
		u.Screens[i].Prototype = path.Join(at, prototypes, s.ID+".html")
		pages = append(pages, "  - "+u.Screens[i].Prototype)
		u.Screens[i].States = slices.Clone(s.States)
		for j, st := range s.States {
			u.Screens[i].States[j].Prototype = path.Join(at, prototypes, uipage.StatePage(s.ID, st.ID))
			pages = append(pages, "  - "+u.Screens[i].States[j].Prototype+" (the state "+st.ID+" of the screen "+s.ID+")")
		}
	}
	fields, err := renderContract(schema.ContractUI, u)
	if err != nil {
		return "", err
	}
	text := "The UI design of this product is in your leaf, in " + at + "/. Odin wrote it for this session, with the product owner's choices. " +
		"It is not part of the leaf: do not change it, do not import from it or link to it. It is removed after the session.\n\n" +
		"- " + at + "/ui.md: the screens, the flows between them, each screen's layout and sections, the owner's choices, and the product's own components as recipes.\n" +
		"- The prototypes, one static page for each screen and one for each state of a screen. Each holds the shell of its screen around the prototype, and loads the stylesheets beside it, and " + at + "/" + prototypes + "/recipes.css builds the product's own components:\n" +
		strings.Join(pages, "\n") + "\n" +
		leafDesignSystem(r.Setup.Design)
	if view != "" {
		published := path.Join(path.Dir(view), prototypes)
		text += "\nWhere a task names a prototype by its path in the project, " + published + "/<screen>.html, that page is " + path.Join(at, prototypes) + "/<screen>.html here.\n"
	}
	compared, err := comparedSection(r, u)
	if err != nil {
		return "", err
	}
	return text + "\n" + fields + compared, nil
}

// leafDesignSystem is the line of the UI design section that names the leaf's copy of the design input: the base
// components, each further stylesheet of the input, and the screenshots.
func leafDesignSystem(in *design.Input) string {
	line := "- The company's design system is the leaf's own copy in " + designCopy + "/: " + designCopy + "/reference/components.css (the base components, in every variant and state)"
	for _, p := range in.Stylesheets() {
		line += ", " + designCopy + "/" + p + " (further base components of the company, which a screen may use beside components.css)"
	}
	return line + " and " + designCopy + "/reference/screenshots/ (how they look, where the design input holds them).\n"
}

// uiDocuments is what a UI design is made of beside its JSON, at paths relative to its folder: ui.md, with what the
// owner chose at its approval point and what it keeps and changes of the earlier designs, and the folder of its prototype pages with what they load.
func uiDocuments(r *run.Run, node string, u schema.UI, front views.Front) ([]document, error) {
	if r.Setup.Design == nil {
		return nil, errors.New("the run has no design input to build its prototypes from")
	}
	files, err := uipage.Files(u, r.Setup.Design)
	if err != nil {
		return nil, err
	}
	compared, err := compareEarlier(r, u)
	if err != nil {
		return nil, err
	}
	md, err := views.UI(u, ownerChoices(r, node), compared, front)
	if err != nil {
		return nil, err
	}
	docs := []document{{"ui.md", md}}
	for _, f := range files {
		docs = append(docs, document{path.Join(prototypes, f.Path), f.Data})
	}
	return docs, nil
}

// writeFolder makes the folder name of the input folder hold docs and nothing else, and returns its path, relative
// to the session's folder. Everything goes through a root at that folder, so no link the leaf holds leads a write
// out of it, and each file is new.
func (f *inputFolder) writeFolder(name string, docs []document) (string, error) {
	if !inputName.MatchString(name) {
		return "", fmt.Errorf("%q can't name an input folder", name)
	}
	if err := f.prepare(); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(f.base)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err := root.Mkdir(f.folder, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	if st, err := root.Lstat(f.folder); err != nil {
		return "", err
	} else if !st.IsDir() {
		return "", fmt.Errorf("%s is %s, not a folder of the leaf's own", f.folder, st.Mode().Type())
	}
	at := path.Join(f.folder, name)
	if err := root.RemoveAll(at); err != nil {
		return "", err
	}
	for _, d := range docs {
		p := path.Join(at, d.path)
		if err := root.MkdirAll(path.Dir(p), 0o755); err != nil {
			return "", err
		}
		out, err := root.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return "", err
		}
		_, err = out.Write(d.data)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return "", err
		}
	}
	return at, nil
}

// screenEarlierBody is the earlier_ui section of a screen session (change ui-design-per-screen): the caller names
// the screen in extra, and the screen must be one of the outline the session declares. The session is shown the
// earlier screen of its id and the recipes of the outline's components only.
func screenEarlierBody(r *run.Run, n schema.Node, who string, extra map[string]string, files *inputFolder) (string, error) {
	o, _, err := outlineScreen(r, n, who, extra)
	if err != nil {
		return "", err
	}
	return earlierScreenBody(r, files, o, extra[extraScreen])
}

// outlineScreen is the outline among the inputs of node n and the entry of the screen that extra names.
func outlineScreen(r *run.Run, n schema.Node, who string, extra map[string]string) (schema.UIOutline, schema.OutlineScreen, error) {
	id := extra[extraScreen]
	if id == "" {
		return schema.UIOutline{}, schema.OutlineScreen{}, &nodeFailure{fmt.Errorf("node %s designs one screen, and nothing says which", who)}
	}
	for _, in := range n.Input {
		if ref, kept := r.State.Outputs[in]; !kept || schema.Contract(ref.Contract) != schema.ContractUIOutline {
			continue
		}
		o, err := loadOutput[schema.UIOutline](r, in)
		if err != nil {
			return o, schema.OutlineScreen{}, &nodeFailure{fmt.Errorf("node %s needs %s: %w", who, in, err)}
		}
		i := slices.IndexFunc(o.Screens, func(s schema.OutlineScreen) bool { return s.ID == id })
		if i < 0 {
			return o, schema.OutlineScreen{}, &nodeFailure{fmt.Errorf("node %s designs the screen %s, which the outline %s does not hold", who, id, in)}
		}
		return o, o.Screens[i], nil
	}
	return schema.UIOutline{}, schema.OutlineScreen{}, &nodeFailure{fmt.Errorf("node %s designs one screen, and no outline of this run is among its inputs", who)}
}

// yourScreen is the section "Your screen" of a screen session: the id the session designs and that screen's entry
// of the outline (its address, purpose, states and the components it may use). The outline input is the whole
// outline, so this section says which entry is the session's.
func yourScreen(r *run.Run, n schema.Node, who string, extra map[string]string) (string, error) {
	_, s, err := outlineScreen(r, n, who, extra)
	if err != nil {
		return "", err
	}
	entry, err := jsonBlock(s)
	if err != nil {
		return "", err
	}
	return "You design one screen of the outline: the screen `" + s.ID + "`. Its entry of the outline:\n\n" + entry, nil
}
