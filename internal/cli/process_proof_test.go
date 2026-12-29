package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/process"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/run"
)

// The proofs of the process library's first slice (spec §4 criteria 1, 2 and 9): the graph voluspa/software, built
// from the parts of the libraries voluspa and jormungandr, is the legacy graph pack software. Each test reads the
// repos beside odin, as they are in the yggdrasil umbrella, from copies, and skips without them.

// The one input that the parts have and the legacy pack, which no change adds inputs to any more, has not (change
// changes-across-repositories, T017): the implementer and each reviewer of its loop read merged_files. In a run of one repository each gets
// the same words there. The proofs want this input in these nodes and sessions and nowhere else.
const (
	addedInput   = "merged_files"
	addedSection = "\n## Input: merged_files\n\nNone: the plan names no file of another repository that this one needs from a merge.\n"
)

var (
	addedNodes    = []string{"software/tasks/implement", "software/tasks/implement reviewer spec-compliance", "software/tasks/implement reviewer simplicity", "software/tasks/implement reviewer quality"}
	addedSessions = regexp.MustCompile(`^gallery-t[0-9]+-implement(-spec-compliance|-simplicity|-quality)?-[0-9]+\.json$`)
)

// The conformance prompt of the parts has one paragraph that the legacy copy has not, from the same change. It holds only for a delta, and the
// legacy pack never judges one, so it would say nothing there. The proofs fail once the copy has it too, and this then goes.
const (
	longerPrompt    = "prompts/conformance.md"
	paragraphBefore = "\nThese are **not** deviations:"
	addedParagraph  = "\nThis holds only for a delta, a spec whose requirements each have a `kind`. When it touches more than one leaf, its\n" +
		"`notes` must say which of them relies on something new of another, or that none does. When the text of the design or of a\n" +
		"requirement shows such a reliance and no note names it, that is a deviation too: name both leaves and what is new. In\n" +
		"any other spec, a leaf that uses another one is not a deviation.\n"
)

// withParagraph is text, the legacy conformance prompt or a session's prompt that holds it, as the parts have it.
func withParagraph(t *testing.T, where, text string) string {
	t.Helper()
	if n := strings.Count(text, paragraphBefore); n != 1 {
		t.Errorf("%s: the legacy text has %q %d times, want once", where, paragraphBefore, n)
	}
	return strings.Replace(text, paragraphBefore, addedParagraph+paragraphBefore, 1)
}

// partsInput is the input of the node or reviewer at where in the parts, whose legacy input is legacy.
func partsInput(where string, legacy []string) []string {
	if !slices.Contains(addedNodes, where) {
		return legacy
	}
	return slices.Insert(slices.Clone(legacy), len(legacy)-1, addedInput) // before resources
}

// partsPrompt is the prompt of session in a run from parts, whose legacy prompt is legacy.
func partsPrompt(t *testing.T, session, legacy string) string {
	t.Helper()
	if strings.HasPrefix(session, "conformance-") {
		return withParagraph(t, session, legacy)
	}
	if !addedSessions.MatchString(session) {
		return legacy
	}
	at := strings.LastIndex(legacy, "\n## Your answer\n") // Odin's own, after the inputs: a prompt can have such a heading too
	if at < 0 {
		t.Errorf("the legacy prompt of %s has no section on the answer", session)
		return legacy
	}
	return legacy[:at] + addedSection + legacy[at:]
}

// fieldDiffs lists the fields of a and b, two values of one struct type, that differ, but the fields in skip. It
// refuses a field it cannot read: a field the schema adds is compared, or the test is told.
func fieldDiffs(t *testing.T, a, b any, skip ...string) []string {
	t.Helper()
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	var out []string
	for i := range va.NumField() {
		f := va.Type().Field(i)
		if !f.IsExported() {
			t.Fatalf("%s.%s is not exported: the proof cannot compare it", va.Type(), f.Name)
		}
		if slices.Contains(skip, f.Name) {
			continue
		}
		if x, y := va.Field(i).Interface(), vb.Field(i).Interface(); !reflect.DeepEqual(x, y) {
			out = append(out, fmt.Sprintf("%s: legacy %#v, parts %#v", f.Name, x, y))
		}
	}
	return out
}

// samePrompt reports a difference between the legacy prompt file legacy (relative to the legacy graph's folder dir)
// and the resolved prompt file flat (a path of files).
func samePrompt(t *testing.T, where, dir, legacy, flat string, files map[string][]byte) {
	t.Helper()
	if legacy == "" || flat == "" {
		if legacy != flat {
			t.Errorf("%s: prompt: legacy %q, parts %q", where, legacy, flat)
		}
		return
	}
	want, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(legacy)))
	if err != nil {
		t.Fatalf("%s: the legacy prompt: %v", where, err)
	}
	if legacy == longerPrompt {
		want = []byte(withParagraph(t, where, string(want)))
	}
	got, ok := files[flat]
	if !ok {
		t.Errorf("%s: the resolved graph names the prompt %s, which the resolution does not hold", where, flat)
	} else if !bytes.Equal(got, want) {
		t.Errorf("%s: the prompt %s is not the bytes of the legacy %s", where, flat, legacy)
	}
}

// sameNodes compares the legacy nodes with the resolved ones, in order, field by field: every field but prompt is
// equal but for the input that the parts add (partsInput), each prompt has the bytes of the legacy one, but for the paragraph of the conformance prompt, and so for the reviewers and the bodies.
func sameNodes(t *testing.T, scope, dir string, legacy, flat []schema.Node, files map[string][]byte) {
	t.Helper()
	ids := func(nodes []schema.Node) []string {
		var out []string
		for _, n := range nodes {
			out = append(out, n.ID)
		}
		return out
	}
	if !slices.Equal(ids(legacy), ids(flat)) {
		t.Errorf("%s: the nodes are %v, want the legacy %v in that order", scope, ids(flat), ids(legacy))
		return
	}
	for i, l := range legacy {
		f, where := flat[i], scope+"/"+l.ID
		l.Input = partsInput(where, l.Input)
		for _, d := range fieldDiffs(t, l, f, "Prompt", "Reviewers", "Body") {
			t.Errorf("%s: %s", where, d)
		}
		samePrompt(t, where, dir, l.Prompt, f.Prompt, files)
		if len(l.Reviewers) != len(f.Reviewers) {
			t.Errorf("%s: %d reviewers, want the legacy %d", where, len(f.Reviewers), len(l.Reviewers))
		} else {
			for j, lr := range l.Reviewers {
				fr, rw := f.Reviewers[j], where+" reviewer "+lr.ID
				lr.Input = partsInput(rw, lr.Input)
				for _, d := range fieldDiffs(t, lr, fr, "Prompt") {
					t.Errorf("%s: %s", rw, d)
				}
				samePrompt(t, rw, dir, lr.Prompt, fr.Prompt, files)
			}
		}
		if (l.Body == nil) != (f.Body == nil) {
			t.Errorf("%s: body: legacy %v, parts %v", where, l.Body != nil, f.Body != nil)
		}
		sameNodes(t, where, dir, l.Body, f.Body, files)
	}
}

// Criterion 1: process.Resolve of voluspa/software, with voluspa and jormungandr read as folders, gives the legacy
// graph software, node by node in its order and field by field; each prompt names a file with the legacy bytes.
func TestTheSoftwareGraphFromPartsResolvesToTheLegacyGraph(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	voluspa, jorm := copyBesideOdin(t, base, "voluspa"), copyBesideOdin(t, base, "jormungandr")
	legacyDir := filepath.Join(voluspa, "software")
	legacy, err := schema.LoadGraph(filepath.Join(legacyDir, "graph.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	res, err := process.Resolve(process.Request{Graph: "voluspa/software", Switches: jormungandr.Switches(), Libraries: map[string]process.Library{
		"voluspa":     {Name: "voluspa", FS: os.DirFS(voluspa), Local: true},
		"jormungandr": {Name: "jormungandr", FS: os.DirFS(jorm), Local: true},
	}})
	if err != nil {
		t.Fatalf("Resolve(voluspa/software) = %v", err)
	}
	pack, err := schema.LoadPack(legacyDir)
	if err != nil {
		t.Fatal(err)
	}
	if res.Name != pack.Name || res.Version != pack.Version || res.DesignInput != pack.DesignInput {
		t.Errorf("the resolved graph is %s %s (design input %v), want the pack's %s %s (%v)", res.Name, res.Version, res.DesignInput,
			pack.Name, pack.Version, pack.DesignInput)
	}
	if res.Flat.Name != legacy.Name || res.Flat.Version != legacy.Version || res.Flat.Schema != legacy.Schema {
		t.Errorf("the flat graph is %s %s schema %d, want the legacy %s %s schema %d", res.Flat.Name, res.Flat.Version, res.Flat.Schema,
			legacy.Name, legacy.Version, legacy.Schema)
	}
	sameNodes(t, "software", legacyDir, legacy.Nodes, res.Flat.Nodes, res.Files)
	// The flat graph's bytes parse to the same graph: what Odin writes as the process pack is what was compared.
	again, err := schema.ParseGraph("graph.yaml", res.FlatYAML)
	if err != nil || !reflect.DeepEqual(again.Nodes, res.Flat.Nodes) {
		t.Errorf("the flat graph's bytes do not parse to the flat graph: %v", err)
	}
}

// libraryCopy copies the repo beside odin into dir/name and makes the copy a git repo of one commit, so a run reads
// it at a commit and pins it, as it reads a library of the umbrella. It returns the copy.
func libraryCopy(t *testing.T, dir, name string) string {
	t.Helper()
	lib := copyBesideOdin(t, dir, name)
	libGit(t, lib, "init", "-q")
	libGit(t, lib, "add", "-A")
	libGit(t, lib, "commit", "-q", "-m", "the library "+name)
	return lib
}

// libraryConfig writes the real realms' factory.yaml with the libraries voluspa and jormungandr, each a git repo
// copied from beside odin, and returns it with the libraries' folders.
func libraryConfig(t *testing.T, r *realRealms) (config string, libs map[string]string) {
	t.Helper()
	base := t.TempDir()
	libs = map[string]string{"voluspa": libraryCopy(t, base, "voluspa"), "jormungandr": libraryCopy(t, base, "jormungandr")}
	extra := "libraries:\n"
	for _, name := range slices.Sorted(maps.Keys(libs)) {
		extra += "  " + name + ": { dir: " + libs[name] + " }\n"
	}
	return r.config(t, extra), libs
}

// ledgerOf reads the run's ledger.
func ledgerOf(t *testing.T, dir, id string) []map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(run.Dir(dir, id), "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(string(b)), "\n") {
		var e map[string]any
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("the ledger of %s: %v", id, err)
		}
		out = append(out, e)
	}
	return out
}

// promptsOf reads the assembled prompt of each session of the run, by its transcript's name.
func promptsOf(t *testing.T, dir, id string) map[string]string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(run.Dir(dir, id), "transcripts", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("the transcripts of %s: %q, %v", id, files, err)
	}
	out := map[string]string{}
	for _, f := range files {
		var tr struct{ Prompt string }
		if b, err := os.ReadFile(f); err != nil || json.Unmarshal(b, &tr) != nil || tr.Prompt == "" {
			t.Fatalf("transcript %s holds no prompt: %v", f, err)
		}
		out[filepath.Base(f)] = tr.Prompt
	}
	return out
}

// Criterion 2: the scripted run of the real realms, on the legacy pack and on voluspa/software from its libraries,
// writes the same ledger names in the same order, stops at the same gates with the same outcomes, and gives every
// session the same prompt, byte for byte but for the section of the input that the parts add and the paragraph of the conformance prompt (partsPrompt). What is a run's own and not its graph's is set aside: the run's id and the
// commits of its project in a prompt (ownValues), the order in which reviewers that run side by side finish
// (ledgerNames), and the sections of the retrospective's record that differ by the run's clock and config or that the
// spec adds to a library run's record (sameRecordInput). The libraries are git repos, so the run reads them at a
// commit and pins them.
//
// serial: the stub engine is first on PATH, which is the process's.
func TestTheRealRealmsBuildTheSameProductFromPartsAsFromThePack(t *testing.T) {
	r := newRealRealms(t)
	legacyDir, legacyID, legacyUI := r.build(t, r.config(t, ""), "software")
	config, libs := libraryConfig(t, r)
	partsDir, partsID, partsUI := r.build(t, config, "voluspa/software")
	if legacyUI != partsUI {
		t.Errorf("the legacy run stopped at the UI gate: %v; the run from parts: %v", legacyUI, partsUI)
	}

	// The run from parts ran the process pack and pinned the libraries at the commits it read.
	st, err := run.LoadState(run.Dir(partsDir, partsID))
	if err != nil || st.Status != run.StatusDone || st.GraphDir != filepath.Join(run.Dir(partsDir, partsID), "process") || st.Fingerprint == "" {
		t.Fatalf("run.json of the run from parts: %+v, %v", st, err)
	}
	u, err := schema.LoadUmbrella(partsDir)
	if err != nil {
		t.Fatal(err)
	}
	for name, dir := range libs {
		if head := gitOut(t, dir, "rev-parse", "HEAD"); u.Libraries[name] != head {
			t.Errorf("umbrella.yaml pins %s at %q, want its HEAD %q", name, u.Libraries[name], head)
		}
	}

	legacySt, err := run.LoadState(run.Dir(legacyDir, legacyID))
	if err != nil {
		t.Fatal(err)
	}

	legacy, parts := ledgerOf(t, legacyDir, legacyID), ledgerOf(t, partsDir, partsID)
	isReviewer := reviewerSessions(r.graph)
	if l, p := ledgerNames(legacy, isReviewer), ledgerNames(parts, isReviewer); !slices.Equal(l, p) {
		t.Errorf("the ledger names differ:\n legacy %q\n parts  %q", l, p)
	}
	if l, p := linesByName(legacy), linesByName(parts); !reflect.DeepEqual(l, p) {
		t.Errorf("the lines of each name differ:\n legacy %q\n parts  %q", l, p)
	}
	gates := func(ledger []map[string]any) []string {
		var out []string
		for _, e := range ledger {
			if ev, _ := e["event"].(string); strings.HasPrefix(ev, "gate_") {
				out = append(out, fmt.Sprintf("%v %s %v %v %v", e["ygg.node.id"], ev, e["ygg.gate.name"], e["ygg.result"], e["ygg.note"]))
			}
		}
		return out
	}
	lg, pg := gates(legacy), gates(parts)
	if len(lg) == 0 || !slices.Equal(lg, pg) {
		t.Errorf("the gates differ:\n legacy %q\n parts  %q", lg, pg)
	}

	lp, pp := promptsOf(t, legacyDir, legacyID), promptsOf(t, partsDir, partsID)
	flat, err := schema.LoadGraph(filepath.Join(st.GraphDir, "graph.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	pairs := map[string]string{}
	conformance := withParagraph(t, longerPrompt, string(mustRead(t, filepath.Join(libs["voluspa"], "software", longerPrompt))))
	promptPairs(t, r.graph.Nodes, flat.Nodes, pairs)
	if l, p := slices.Sorted(maps.Keys(lp)), slices.Sorted(maps.Keys(pp)); !slices.Equal(l, p) {
		t.Errorf("the sessions differ:\n legacy %q\n parts  %q", l, p)
	}
	added := 0
	for name, want := range lp {
		if addedSessions.MatchString(name) {
			added++
		}
		got, ok := pp[name]
		if !ok {
			continue
		}
		l, p := withoutRecord(ownValues(partsPrompt(t, name, want), legacySt)), withoutRecord(ownValues(got, st))
		if l.record != nil || p.record != nil {
			sameRecordInput(t, name, l.record, p.record, pairs, conformance)
		}
		if p.rest != l.rest {
			t.Errorf("the prompt of %s differs from the legacy run's:\n%s", name, firstDiff(l.rest, p.rest))
		}
	}
	if added < len(addedNodes) {
		t.Errorf("%d sessions are to have the input %s, want at least the %d of one task", added, addedInput, len(addedNodes))
	}
}

// recordInput heads the run's record in the prompt of the retrospective.
const recordInput = "\n## Input: record\n"

// promptParts is a prompt cut at its record input: the record's sections by name, and the rest of the prompt.
type promptParts struct {
	rest   string
	record map[string]string
}

// withoutRecord cuts the record input out of a prompt, up to the next section of the prompt, and splits it at its
// sections.
func withoutRecord(prompt string) promptParts {
	before, after, ok := strings.Cut(prompt, recordInput)
	if !ok {
		return promptParts{rest: prompt}
	}
	record, rest := after, ""
	if i := strings.Index(after, "\n## "); i >= 0 {
		record, rest = after[:i], after[i:]
	}
	out := promptParts{rest: before + recordInput + "<record>" + rest, record: map[string]string{}}
	for _, sec := range strings.Split(record, "\n### ")[1:] {
		name, body, _ := strings.Cut(sec, "\n")
		out.record[name] = body
	}
	return out
}

// promptPairs pairs, node by node and reviewer by reviewer, each prompt of the legacy graph with the prompt of the
// same node in the process pack's graph, into pairs: legacy prompts/X.md with parts/<library>/<level>/<part>/<file>.
// A legacy prompt that two nodes use must pair with one prompt of the process pack.
func promptPairs(t *testing.T, legacy, flat []schema.Node, pairs map[string]string) {
	t.Helper()
	pair := func(where, l, f string) {
		if (l == "") != (f == "") || (pairs[l] != "" && pairs[l] != f) {
			t.Errorf("%s: the legacy prompt %q pairs with %q and %q", where, l, pairs[l], f)
		}
		if l != "" {
			pairs[l] = f
		}
	}
	if len(legacy) != len(flat) {
		t.Fatalf("the process pack's graph has %d nodes in a scope, the legacy %d", len(flat), len(legacy))
	}
	for i, l := range legacy {
		f := flat[i]
		if l.ID != f.ID || len(l.Reviewers) != len(f.Reviewers) {
			t.Fatalf("the process pack's graph has %s with %d reviewers where the legacy has %s with %d", f.ID, len(f.Reviewers), l.ID, len(l.Reviewers))
		}
		pair(l.ID, l.Prompt, f.Prompt)
		for j, rv := range l.Reviewers {
			pair(l.ID+" reviewer "+rv.ID, rv.Prompt, f.Reviewers[j].Prompt)
		}
		promptPairs(t, l.Body, f.Body, pairs)
	}
}

// sameRecordInput compares the record each run gave its retrospective (spec §3.9). Each section is the same, but
// what is the run's own or what the spec adds to a library run's record: the hash of factory.yaml, which names the
// libraries; the times, which are the clock's; in setup, the hash of the graph pack, which is the process pack, and the
// name of each of the graph's prompts, which is its path in that pack: each legacy prompts/X.md is paired through
// pairs with the prompt of the same node in the process pack, and the two have the same hash (a realm's prompt,
// <realm>:<path>, keeps its name and its hash); and the process the run of parts ran.
func sameRecordInput(t *testing.T, session string, legacy, parts map[string]string, pairs map[string]string, conformance string) {
	t.Helper()
	if _, ok := legacy["process"]; ok {
		t.Errorf("%s: the legacy run's record names a process", session)
	}
	var process schema.Process
	if err := json.Unmarshal([]byte(fenced(parts["process"])), &process); err != nil || process.Graph != "voluspa/software" || process.Local || len(process.Parts) == 0 {
		t.Errorf("%s: the record of the run from parts names the process %+v (%v), want voluspa/software read at commits", session, process, err)
	}
	for name, body := range legacy {
		switch name {
		case "config_sha256", "time":
			continue
		case "setup":
			var l, p map[string]any
			if json.Unmarshal([]byte(fenced(body)), &l) != nil || json.Unmarshal([]byte(fenced(parts[name])), &p) != nil {
				t.Errorf("%s: the setup is no JSON:\n%s\n%s", session, body, parts[name])
				continue
			}
			for _, key := range []string{"graph", "prompts"} {
				lv, _ := l[key].(map[string]any)
				pv, _ := p[key].(map[string]any)
				if key == "graph" && !slices.Equal(slices.Sorted(maps.Keys(lv)), slices.Sorted(maps.Keys(pv))) {
					t.Errorf("%s: setup.graph names %v, want the legacy %v", session, slices.Sorted(maps.Keys(pv)), slices.Sorted(maps.Keys(lv)))
				}
				if key == "prompts" {
					samePromptHashes(t, session, lv, pv, pairs, conformance)
				}
				delete(l, key)
				delete(p, key)
			}
			if !reflect.DeepEqual(l, p) {
				t.Errorf("%s: the setup differs:\n legacy %v\n parts  %v", session, l, p)
			}
		default:
			if parts[name] != body {
				t.Errorf("%s: the record's %s differs from the legacy run's:\n%s", session, name, firstDiff(body, parts[name]))
			}
		}
	}
	for name := range parts {
		if _, ok := legacy[name]; !ok && name != "process" {
			t.Errorf("%s: the record of the run from parts has a section %s that the legacy run's lacks", session, name)
		}
	}
}

// fenced is the text of a section's fenced block.
func fenced(section string) string {
	_, after, _ := strings.Cut(section, "```json\n")
	body, _, _ := strings.Cut(after, "\n```")
	return body
}

// samePromptHashes compares setup.prompts of the two records: a realm's prompt (<realm>:<path>) by its name and hash,
// and each prompt of the legacy graph with the one pairs gives it in the process pack, by hash: conformance is the text of
// that one as the parts have it. The run from parts
// holds no other prompt.
func samePromptHashes(t *testing.T, session string, legacy, parts map[string]any, pairs map[string]string, conformance string) {
	t.Helper()
	seen := map[string]bool{}
	for key, hash := range legacy {
		want := key
		if !strings.Contains(key, ":") {
			if want = pairs[key]; want == "" {
				t.Errorf("%s: setup.prompts names %s, which no node of the legacy graph names", session, key)
				continue
			}
		}
		if key == longerPrompt {
			hash = fmt.Sprintf("%x", sha256.Sum256([]byte(conformance)))
		}
		seen[want] = true
		if got, ok := parts[want]; !ok || got != hash {
			t.Errorf("%s: setup.prompts: %s is %v in the run from parts, want the hash %v of the legacy %s", session, want, got, hash, key)
		}
	}
	for key := range parts {
		if !seen[key] {
			t.Errorf("%s: setup.prompts of the run from parts names %s, which pairs with no legacy prompt", session, key)
		}
	}
}

// reviewerSessions reports whether a ledger name is the session of a reviewer of one of the graph's loops:
// <loop's session>-<reviewer id>.
func reviewerSessions(g *schema.Graph) func(string) bool {
	var ids []string
	var walk func([]schema.Node)
	walk = func(nodes []schema.Node) {
		for _, n := range nodes {
			for _, rv := range n.Reviewers {
				ids = append(ids, "-"+rv.ID)
			}
			walk(n.Body)
		}
	}
	walk(g.Nodes)
	return func(name string) bool {
		return slices.ContainsFunc(ids, func(id string) bool { return strings.HasSuffix(name, id) })
	}
}

// ledgerNames lists the ledger's lines as "<name> <event>", in order. The reviewers of a loop's attempt run side by
// side (SB-T05), and their lines interleave as they happen to finish: the lines of one round, from a reviewer's line
// to the last reviewer's line after it, the lines with no name among them (their sandboxes) included, are sorted.
// Each name's own lines keep their order, which linesByName compares.
func ledgerNames(ledger []map[string]any, reviewer func(string) bool) []string {
	var out []string
	for _, e := range ledger {
		node, _ := e["ygg.node.id"].(string)
		out = append(out, fmt.Sprintf("%s %v", node, e["event"]))
	}
	name := func(i int) string { node, _ := ledger[i]["ygg.node.id"].(string); return node }
	for i := 0; i < len(out); i++ {
		if !reviewer(name(i)) {
			continue
		}
		end := i
		for j := i + 1; j < len(out) && (reviewer(name(j)) || name(j) == ""); j++ {
			if reviewer(name(j)) {
				end = j
			}
		}
		slices.Sort(out[i : end+1])
		i = end
	}
	return out
}

// linesByName lists, for each name of the ledger, its events in order.
func linesByName(ledger []map[string]any) map[string][]string {
	out := map[string][]string{}
	for _, e := range ledger {
		node, _ := e["ygg.node.id"].(string)
		out[node] = append(out[node], fmt.Sprint(e["event"]))
	}
	return out
}

// commitID is a commit as a prompt names it, whole or by its first 12 digits.
var commitID = regexp.MustCompile(`\b(?:[0-9a-f]{40}|[0-9a-f]{12})\b`)

// ownValues replaces in a prompt what is the run's own and not its graph's: the run's id, the days that the run worked
// on, from the one it was created on to the last, in UTC, and each commit of the project, which git names by its time
// and author, by its rank among the prompt's commits.
func ownValues(prompt string, st *run.State) string {
	prompt = strings.ReplaceAll(prompt, st.ID, "<run>")
	for day := st.Created.UTC(); ; day = day.AddDate(0, 0, 1) {
		prompt = strings.ReplaceAll(prompt, day.Format(time.DateOnly), "<day>")
		if day.Format(time.DateOnly) >= st.Updated.UTC().Format(time.DateOnly) {
			break
		}
	}
	rank := map[string]string{}
	return commitID.ReplaceAllStringFunc(prompt, func(c string) string {
		if rank[c] == "" {
			rank[c] = fmt.Sprintf("<commit %d>", len(rank)+1)
		}
		return rank[c]
	})
}

// Two runs of one graph give one prompt, whatever the days they ran on: a run's days are its own, as its id is. A date
// of another day stays, so that a wrong one is seen.
func TestOwnValuesSetsTheRunsDaysAside(t *testing.T) {
	t.Parallel()
	made := func(id, created, updated string) *run.State {
		at := func(s string) time.Time {
			v, err := time.Parse(time.RFC3339, s)
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
		return &run.State{ID: id, Created: at(created), Updated: at(updated)}
	}
	prompt := func(today, folder, other string) string {
		return "## Input: date\n\n" + today + "\n\nSee docs/2-engineering/ui/" + folder + "-gallery, and the note of " + other + ".\n"
	}
	before := made("r1", "2026-12-28T23:50:00Z", "2026-12-28T23:55:00Z")
	after := made("r2", "2026-12-29T00:01:00Z", "2026-12-29T00:06:00Z")
	// This one began before midnight and ended after it; its times are of another zone, and its days are those of UTC.
	over := made("r3", "2026-12-29T00:59:00+01:00", "2026-12-29T00:01:00Z")

	want := ownValues(prompt("2026-12-28", "2026-12-28", "2026-10-24"), before)
	for _, c := range []struct {
		name, got string
	}{
		{"a run of the next day", ownValues(prompt("2026-12-29", "2026-12-29", "2026-10-24"), after)},
		{"a run over midnight", ownValues(prompt("2026-12-29", "2026-12-28", "2026-10-24"), over)},
	} {
		if c.got != want {
			t.Errorf("%s: %s", c.name, firstDiff(want, c.got))
		}
	}
	for _, wrong := range []string{
		ownValues(prompt("2026-12-28", "2026-12-29", "2026-10-24"), before), // the next day, which this run never saw
		ownValues(prompt("2026-12-29", "2026-12-29", "2026-10-23"), after),  // another date than the note's
	} {
		if wrong == want {
			t.Errorf("a wrong date is not seen:\n%s", wrong)
		}
	}
}

// firstDiff shows where two texts first differ.
func firstDiff(a, b string) string {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	from := max(0, i-80)
	return fmt.Sprintf("at byte %d:\n legacy …%q\n parts  …%q", i, a[from:min(len(a), i+80)], b[from:min(len(b), i+80)])
}

// Criterion 9: ygg graph --run serves the view of a run of voluspa/software from its libraries, as it serves a run
// of a pack: the run's pack is its process pack, unchanged, every name of its ledger has a place in the view, and the
// watch page's map of the run is drawn from the process pack.
//
// serial: the stub engine is first on PATH, which is the process's.
func TestTheWatchPageShowsALibraryRun(t *testing.T) {
	r := newRealRealms(t)
	config, _ := libraryConfig(t, r)
	dir, id, _ := r.build(t, config, "voluspa/software")

	address, stop := graphServing(t, "graph", "--config", config, "--project", dir, "--run", id)
	client := &http.Client{Timeout: 30 * time.Second}
	get := func(path string) []byte {
		t.Helper()
		res, err := client.Get(address + path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("%s = %d, %v: %s", path, res.StatusCode, err, body)
		}
		return body
	}
	v, err := schema.Decode[schema.RunView](schema.ContractRunView, get("api/run?id="+id))
	if err != nil {
		t.Fatalf("the run view: %v", err)
	}
	pack := filepath.Join(run.Dir(dir, id), "process")
	if v.Run.ID != id || v.Run.Status != string(run.StatusDone) || v.Pack.State != "same" || v.Pack.Dir != pack || v.Pack.Name != r.pack.Name {
		t.Errorf("the run view's head %+v and pack %+v; want run %s done, on its process pack %s, unchanged", v.Run, v.Pack, id, pack)
	}
	if len(v.Unplaced) != 0 {
		t.Errorf("the run view places no node for %+v; want every name of the ledger placed", v.Unplaced)
	}
	var shown []string
	for _, n := range v.Nodes {
		shown = append(shown, n.ID)
		if n.State != "done" {
			t.Errorf("the run view shows the node %s %s, want done", n.ID, n.State)
		}
	}
	for _, n := range r.graph.Nodes {
		if !slices.Contains(shown, n.ID) {
			t.Errorf("the run view has no node %s of the graph: %q", n.ID, shown)
		}
	}
	if v.TaskCounts.Total != 3 || v.TaskCounts.Done != 3 {
		t.Errorf("the run view counts the tasks %+v; want the 3 tasks done", v.TaskCounts)
	}
	m, err := schema.Decode[schema.GraphView](schema.ContractGraphView, get("api/view?run="+id))
	if err != nil || len(m.Nodes) == 0 {
		t.Errorf("the map of the run: %d nodes, %v", len(m.Nodes), err)
	}
	if page := get(""); !bytes.Contains(page, []byte("<html")) {
		t.Errorf("the watch page is no page: %.200s", page)
	}
	if code, printed := stop(); code != ExitDone || !strings.Contains(printed, address+"#run="+id) {
		t.Errorf("ygg graph: exit %d, want the address %s#run=%s; printed:\n%s", code, address, id, printed)
	}
}

// reviewerCaps lists the max_turns of the reviewers of the loop with the id, by reviewer id, anywhere in the graph.
func reviewerCaps(nodes []schema.Node, loop string) (map[string]int, bool) {
	for _, n := range nodes {
		if n.ID == loop && len(n.Reviewers) > 0 {
			caps := map[string]int{}
			for _, rv := range n.Reviewers {
				caps[rv.ID] = rv.MaxTurns
			}
			return caps, true
		}
		if caps, ok := reviewerCaps(n.Body, loop); ok {
			return caps, true
		}
	}
	return nil, false
}

// A step's turn cap is a parameter (change 2026-12-10-configurable-turns): the graph voluspa/software exposes
// quality-turns, which `--set` or factory.yaml's params give to the reviewer quality of the task loop, and the
// process record lists the cap with the layer that gave it.
func TestAGraphParameterSetsAReviewersTurnCap(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	voluspa, jorm := copyBesideOdin(t, base, "voluspa"), copyBesideOdin(t, base, "jormungandr")
	resolve := func(run map[string]string, factory map[string]any) *process.Resolved {
		t.Helper()
		res, err := process.Resolve(process.Request{Graph: "voluspa/software", Switches: jormungandr.Switches(), Run: run, Factory: factory,
			Libraries: map[string]process.Library{
				"voluspa":     {Name: "voluspa", FS: os.DirFS(voluspa), Local: true},
				"jormungandr": {Name: "jormungandr", FS: os.DirFS(jorm), Local: true},
			}})
		if err != nil {
			t.Fatalf("Resolve(voluspa/software, run %v, factory %v) = %v", run, factory, err)
		}
		return res
	}
	const path = "tasks.implement.quality.turns"
	for _, c := range []struct {
		name    string
		run     map[string]string
		factory map[string]any
		quality int
		layer   string
	}{
		{"defaults", nil, nil, 30, "graph"},
		{"--set", map[string]string{"quality-turns": "50"}, nil, 50, "run"},
		{"factory.yaml params", nil, map[string]any{"quality-turns": 50}, 50, "factory"},
	} {
		t.Run(c.name, func(t *testing.T) {
			res := resolve(c.run, c.factory)
			caps, ok := reviewerCaps(res.Flat.Nodes, "implement")
			if !ok {
				t.Fatal("the flat graph has no loop implement with reviewers")
			}
			want := map[string]int{"spec-compliance": 30, "simplicity": 30, "quality": c.quality}
			if !reflect.DeepEqual(caps, want) {
				t.Errorf("the reviewers' max_turns = %v, want %v", caps, want)
			}
			var found *schema.ProcessParam
			for i := range res.Record.Params {
				if res.Record.Params[i].Path == path {
					found = &res.Record.Params[i]
				}
			}
			if found == nil {
				t.Fatalf("the process record lists no %s: %v", path, res.Record.Params)
			}
			if fmt.Sprint(found.Value) != fmt.Sprint(c.quality) || found.Layer != c.layer {
				t.Errorf("%s = %v from layer %s, want %d from %s", path, found.Value, found.Layer, c.quality, c.layer)
			}
		})
	}
}

// reviewerTimeouts lists the Timeout of the reviewers of the loop with the id, by reviewer id, anywhere in the graph.
func reviewerTimeouts(nodes []schema.Node, loop string) (map[string]time.Duration, bool) {
	for _, n := range nodes {
		if n.ID == loop && len(n.Reviewers) > 0 {
			limits := map[string]time.Duration{}
			for _, rv := range n.Reviewers {
				limits[rv.ID] = time.Duration(rv.Timeout)
			}
			return limits, true
		}
		if limits, ok := reviewerTimeouts(n.Body, loop); ok {
			return limits, true
		}
	}
	return nil, false
}

// A step's time limit is a parameter (task TL): the graph voluspa/software exposes quality-timeout, which `--set` or
// factory.yaml's params give to the reviewer quality of the task loop, and the process record lists the limit with the
// layer that gave it.
func TestAGraphParameterSetsAReviewersTimeLimit(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	voluspa, jorm := copyBesideOdin(t, base, "voluspa"), copyBesideOdin(t, base, "jormungandr")
	resolve := func(run map[string]string, factory map[string]any) *process.Resolved {
		t.Helper()
		res, err := process.Resolve(process.Request{Graph: "voluspa/software", Switches: jormungandr.Switches(), Run: run, Factory: factory,
			Libraries: map[string]process.Library{
				"voluspa":     {Name: "voluspa", FS: os.DirFS(voluspa), Local: true},
				"jormungandr": {Name: "jormungandr", FS: os.DirFS(jorm), Local: true},
			}})
		if err != nil {
			t.Fatalf("Resolve(voluspa/software, run %v, factory %v) = %v", run, factory, err)
		}
		return res
	}
	const path = "tasks.implement.quality.timeout"
	for _, c := range []struct {
		name    string
		run     map[string]string
		factory map[string]any
		quality time.Duration
		layer   string
	}{
		{"defaults", nil, nil, 15 * time.Minute, "graph"},
		{"--set", map[string]string{"quality-timeout": "20m"}, nil, 20 * time.Minute, "run"},
		{"factory.yaml params", nil, map[string]any{"quality-timeout": "20m"}, 20 * time.Minute, "factory"},
	} {
		t.Run(c.name, func(t *testing.T) {
			res := resolve(c.run, c.factory)
			limits, ok := reviewerTimeouts(res.Flat.Nodes, "implement")
			if !ok {
				t.Fatal("the flat graph has no loop implement with reviewers")
			}
			want := map[string]time.Duration{"spec-compliance": 15 * time.Minute, "simplicity": 15 * time.Minute, "quality": c.quality}
			if !reflect.DeepEqual(limits, want) {
				t.Errorf("the reviewers' timeouts = %v, want %v", limits, want)
			}
			var found *schema.ProcessParam
			for i := range res.Record.Params {
				if res.Record.Params[i].Path == path {
					found = &res.Record.Params[i]
				}
			}
			if found == nil {
				t.Fatalf("the process record lists no %s: %v", path, res.Record.Params)
			}
			if got := fmt.Sprint(found.Value); got != strings.TrimSuffix(c.quality.String(), "0s") || found.Layer != c.layer {
				t.Errorf("%s = %v from layer %s, want %v from %s", path, found.Value, found.Layer, c.quality, c.layer)
			}
		})
	}
}
