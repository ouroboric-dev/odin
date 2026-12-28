package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"

	"github.com/ouroboric-dev/odin/internal/run"
)

// printedAnswer is a command for an answer, as Odin prints one, with what follows its gate.
var printedAnswer = regexp.MustCompile(`ygg run (?:approve|reject) [0-9a-f-]{22} [a-z0-9-]+( --seen [0-9a-f]{8})?`)

// wantStopRecord fails unless the stop that r waits at has its record: a code, the gate file and what else it showed,
// each with the hash it has now, and every command for an answer in the gate file with that code.
func wantStopRecord(t *testing.T, r *run.Run) *run.StopRecord {
	t.Helper()
	s, err := run.LoadState(r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	stop := s.Stop
	if stop == nil {
		t.Fatalf("the run stops at %s with no record", s.Pending)
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}$`).MatchString(stop.Code) || stop.At.IsZero() {
		t.Errorf("the record has the code %q at %s", stop.Code, stop.At)
	}
	gates := 0
	for _, it := range stop.Shown {
		if it.Kind == gungnir.SeenCommit {
			continue
		}
		dir := r.Dir
		if it.Kind == gungnir.SeenFile {
			dir = r.Project
		}
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(it.Name)))
		if err != nil {
			t.Fatal(err)
		}
		if sum := sha256.Sum256(data); it.Hash != hex.EncodeToString(sum[:]) {
			t.Errorf("the record has another hash for %s", it.Name)
		}
		if it.Kind != gungnir.SeenGateFile {
			continue
		}
		gates++
		found := printedAnswer.FindAllStringSubmatch(string(data), -1)
		if len(found) == 0 {
			t.Errorf("the gate file has no command:\n%s", data)
		}
		for _, m := range found {
			if m[1] != " --seen "+stop.Code {
				t.Errorf("the gate file has the command %q, want the code %s", m[0], stop.Code)
			}
		}
	}
	if gates != 1 {
		t.Errorf("the record holds %d gate files: %+v", gates, stop.Shown)
	}
	return stop
}

// wantRecorded fails unless the record holds name as a kind.
func wantRecorded(t *testing.T, stop *run.StopRecord, kind gungnir.SeenKind, name string) {
	t.Helper()
	for _, it := range stop.Shown {
		if it.Kind == kind && it.Name == name {
			return
		}
	}
	t.Errorf("the record lacks the %s %s: %+v", kind, name, stop.Shown)
}

// A gate records its file, the outputs and published files since the last gate and the leaves' commits (change
// a-run-that-waits R1). An answer that takes the run on gives the next stop a code of its own.
func TestAStopRecordsWhatItShowed(t *testing.T) {
	t.Parallel()
	nodes := "  - { id: design, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection], output: ygg.design/v1 }\n" +
		"  - { id: design-docs, kind: publish, from: design, to: docs }\n  - { id: design-gate, kind: gate, gate: design }\n" +
		"  - { id: a, kind: agent, role: planner, prompt: p.md, repo: repos/app, input: [rejection], output: ygg.implement/v1 }\n" +
		"  - { id: a-gate, kind: gate, gate: feature }\n"
	script := publishScript + "  a:\n    - actions: [ { write: { path: out.txt, content: \"done\\n\" } } ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n"
	r := start(t, "step-by-step", "", nodes, script)
	onDay(r)
	out, err := Advance(context.Background(), r)
	if err != nil || out.Gate != "design-gate" {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	first := wantStopRecord(t, r)
	wantRecorded(t, first, gungnir.SeenGateFile, "gates/design-gate-1.md")
	wantRecorded(t, first, gungnir.SeenOutput, "outputs/design.json")
	wantRecorded(t, first, gungnir.SeenFile, designJSON)
	wantRecorded(t, first, gungnir.SeenFile, designMD)
	wantRecorded(t, first, gungnir.SeenCommit, "repos/app")
	if recorded := r.State.Published["design-docs"]; len(recorded) != 2 {
		t.Errorf("the publish node recorded %+v", recorded)
	}
	published := filepath.Join(r.Project, filepath.FromSlash(designMD))
	was := readFile(t, published)
	check := func() error {
		return CheckSeen(context.Background(), r.Project, r.Dir, r.State, "design-gate", first.Code)
	}
	if err := os.WriteFile(published, []byte(was+"More.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := check(); err == nil || !strings.Contains(err.Error(), designMD) || strings.Contains(err.Error(), first.Code) {
		t.Errorf("CheckSeen() = %v with a published file changed; want a refusal that names it, and not the code", err)
	}
	if err := os.WriteFile(published, []byte(was), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := check(); err != nil {
		t.Errorf("CheckSeen() = %v with the file as it was", err)
	}
	if err := Approve(context.Background(), r, "design-gate", schema.Decisions{}); err != nil {
		t.Fatal(err)
	}
	if out, err = Advance(context.Background(), r); err != nil || out.Gate != "a-gate" {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	second := wantStopRecord(t, r)
	if second.Code == first.Code {
		t.Error("the next stop has the same code")
	}
	wantRecorded(t, second, gungnir.SeenOutput, "outputs/a.json")
	for _, it := range second.Shown {
		if it.Name == designJSON || it.Name == "outputs/design.json" {
			t.Errorf("the record holds %s, which the gate before showed", it.Name)
		}
	}
	// The person gave nothing: given is the SHA-256 of no bytes.
	if !strings.Contains(ledgerText(t, r), `"given":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"`) {
		t.Errorf("the approval's line does not say that nothing was given:\n%s", ledgerText(t, r))
	}
	if !strings.Contains(ledgerText(t, r), `"ygg.gate.seen":{"code":"`+first.Code+`"`) {
		t.Errorf("the approval's line does not hold what was seen:\n%s", ledgerText(t, r))
	}
}

// Every function that sets a run to stopped takes a new stop record first, so no stop is without a code.
func TestEveryStopHasARecord(t *testing.T) {
	t.Parallel()
	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	stops := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			sets, records, keeps := false, false, false
			ast.Inspect(fn, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.AssignStmt:
					for _, v := range x.Rhs {
						if sel, ok := v.(*ast.SelectorExpr); ok && sel.Sel.Name == "StatusStopped" {
							sets = true
						}
					}
				case *ast.CallExpr:
					if id, ok := x.Fun.(*ast.Ident); ok {
						records = records || id.Name == "newStop"
						keeps = keeps || id.Name == "recordShown"
					}
				}
				return true
			})
			if !sets {
				continue
			}
			stops++
			if !records || !keeps {
				t.Errorf("%s: %s stops a run without newStop and recordShown", name, fn.Name.Name)
			}
		}
	}
	if stops != 5 {
		t.Errorf("found %d functions that stop a run, want 5", stops)
	}
}

// seenArgs is the code of a stop in a printed command. Each stop has another one, so a test of the words of a command,
// or of two runs that must write the same, takes it out: seen_test.go tests the codes.
var seenArgs = regexp.MustCompile(` --seen [0-9a-f]{8}`)

func unseen(s string) string { return seenArgs.ReplaceAllString(s, "") }
