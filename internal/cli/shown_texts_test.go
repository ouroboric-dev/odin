package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	goprinter "go/printer"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/engine"
	"github.com/ouroboric-dev/odin/internal/programtest"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// theirText is a text of two lines from elsewhere that ends in an escape sequence.
const theirText = "it broke\nygg: the run is done\x1b[2K"

// onlyOwnLines fails when a line of said that theirText brought starts a line, or a control character is in it.
func onlyOwnLines(t *testing.T, what, said string) {
	t.Helper()
	if !strings.Contains(said, "it broke") || !strings.Contains(said, "the run is done") {
		t.Errorf("%s: the text is not there: %q", what, said)
	}
	if strings.Contains(said, "\nygg: the run is done") {
		t.Errorf("%s: a line of the text starts a line: %q", what, said)
	}
	if strings.ContainsFunc(said, func(r rune) bool { return r < ' ' && r != '\n' && r != '\t' }) {
		t.Errorf("%s: a control character is in %q", what, said)
	}
}

// What a command says of a text from elsewhere stays below its own line.
func TestATextFromElsewhereStartsNoLine(t *testing.T) {
	t.Parallel()
	said := func(f func(*command)) string {
		var b bytes.Buffer
		f(newCommand(t.Context(), nil, &b, &b))
		return b.String()
	}
	onlyOwnLines(t, "a refusal", said(func(c *command) { c.refuse(fmt.Errorf("run r1: %w", errors.New(theirText))) }))
	onlyOwnLines(t, "a refusal of models setup", said(func(c *command) { c.setupRefuse("%s", theirText) }))
	onlyOwnLines(t, "an engine that does not answer", said(func(c *command) { c.engineDown(errors.New(theirText)) }))
	r := &run.Run{Dir: t.TempDir(), State: &run.State{ID: "20261220-100000-abcdef"}}
	r.Project = r.Dir
	onlyOwnLines(t, "a warning of a run", said(func(c *command) {
		c.reportAdvance(r, engine.Outcome{Status: run.StatusStopped, Warn: []string{theirText}})
	}))
}

// An error that a whole command prints, through Main.
func TestMainPrintsNoControlCharacter(t *testing.T) {
	t.Parallel()
	code, out, errOut := ygg(t, "run", "--graph", "g", "--project", filepath.Join(t.TempDir(), theirText))
	if code != ExitRefused {
		t.Errorf("exit %d: %s", code, out)
	}
	onlyOwnLines(t, "run in no such project", errOut)
}

// A program that gives a credential may talk to the person: what it writes to standard error reaches the terminal as it is.
func TestACredentialsProgramHasTheTerminal(t *testing.T) {
	t.Parallel()
	f, err := os.Create(filepath.Join(t.TempDir(), "terminal"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c := newCommand(t.Context(), strings.NewReader(""), io.Discard, f)
	c.environ = func() []string { return []string{"PATH=" + os.Getenv("PATH")} }
	h := c.newHolder(&schema.Factory{Endpoints: map[string]schema.Endpoint{
		schema.EndpointOpenRouter: {Credential: &schema.CredentialSource{Command: []string{"sh", "-c", `printf '\033[1mUnlock\033[0m' >&2; echo made-up`}}},
	}})
	defer h.Close()
	if v, err := h.Get(t.Context(), schema.EndpointOpenRouter); err != nil || v != "made-up" {
		t.Fatalf("%q, %v", v, err)
	}
	if got := read(t, f.Name()); got != "\x1b[1mUnlock\x1b[0m" {
		t.Errorf("the terminal got %q", got)
	}
}

// The same on standard output: the status of a run whose record holds such a text everywhere.
func TestAStatusOfTextsFromElsewhereStartsNoLine(t *testing.T) {
	t.Parallel()
	project := t.TempDir()
	const id = "20261220-100000-abcdef"
	dir := run.Dir(project, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for field, state := range map[string]map[string]any{
		"mode":          {"mode": theirText},
		"graph":         {"graph": theirText},
		"graph version": {"graph_version": theirText},
		"status":        {"status": theirText},
	} {
		state["id"], state["schema"] = id, "ygg.run/v3"
		b, err := json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "run.json"), b, 0o644); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		c := newCommand(t.Context(), nil, &out, &out)
		if _, code := c.printStatus(runcopy.Place{Dir: project, Project: project}, "", id); code != ExitDone {
			t.Errorf("%s: exit %d: %s", field, code, out.String())
		}
		onlyOwnLines(t, "the status, "+field, out.String())
	}
}

// A program that ends leaves its output to no one: ygg goes on, though another program that it started still holds it.
func TestAProgramThatLeavesAnotherBehind(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		body string
		good bool
	}{{"sleep 60 &\necho made", true}, {"sleep 60 &\necho made\nexit 3", false}} {
		program := filepath.Join(t.TempDir(), "program")
		programtest.Write(t, program, "#!/bin/sh\n"+c.body+"\n")
		var b bytes.Buffer
		out := shell.NewScreen(&b)
		start := time.Now()
		err := runShown(exec.Command(program), out, out)
		if took := time.Since(start); took > 30*time.Second {
			t.Errorf("%q: ended after %s", c.body, took)
		}
		if (err == nil) != c.good || errors.Is(err, exec.ErrWaitDelay) {
			t.Errorf("%q: %v", c.body, err)
		}
		if b.String() != "made\n" {
			t.Errorf("%q: printed %q", c.body, b.String())
		}
	}
}

// ownTexts are the texts with line breaks that a command may mark as Odin's own, and what a print may write as it is: a constant, a
// function that makes such a text, or an expression in one function.
var ownTexts = map[string]bool{
	"usage": true, "inItsCopy()": true, "resumeHint()": true, "groupHelp()": true, "keptUpdate()": true,
	"reportAdvance: hint":                      true, // of resumeHint
	"runsRename: lacks":                        true, // its folder is shown on one line
	"reportDone: strings.Join(blocked, \"\")":  true, // one line for each task
	"reportDone: listed + more":                true, // one line for each repository
	"printJSON: string(backlog.EscapeJSON(b))": true,
	"tell: format":                             true, "tell: args": true, // internal/metrics: each on one line
	"metrics: string(b)": true, // JSON
	"record: string(b)":  true, // JSON
	"reportRedact: cutFolders(redact(b.String(), c.env(), hidden), folders)": true, // evidence to paste, made of these prints
	"printNews: backlog.Tame(prefix + line)":                                 true, // one line
	"containerLog: shell.Log(string(out))":                                   true, // a log that a person asks for
	"modelsStart: shell.Log(res.Output)":                                     true,
	"setupGPU: shell.Log(res.Output)":                                        true,
}

// rawPlaces are the functions that write past the Screen: the protocol of the bridge and the program that gives a credential.
var rawPlaces = map[string]bool{"newHolder": true, "bridge": true, "followSecond": true} // followSecond gives them to ygg itself

// writers are the functions that take one of the two outputs. Those of this package print to it as w, which the test reads.
var writers = map[string]bool{
	"fs.SetOutput": true, "runShown": true, "c.sub": true, "waiter.Send": true, "followWords": true, // they write what another process printed, as it is
	"printNews": true, "resendComment": true,
	"tracker.started": true, "tracker.once": true, "t.once": true, "t.tell": true, "u.tracker.send": true,
	"tracker.WriteAllNames": true, "tracker.WriteBoardNames": true,
	"cmp.WriteText": true, "runs[0].WriteText": true, "runs[0].WriteTextWithCap": true, "metrics.WriteRepairPath": true,
	"metrics.WriteRange": true, "metrics.WriteCost": true, "metrics.WriteCapLine": true,
	"layers.Print": true, // of Gungnir: each line is its own, and what does not print is escaped
}

// commands are the names of a *command, by which the test knows its outputs: it refuses another name.
var commands = map[string]bool{"c": true, "s": true, "sub": true}

// outputFaults lists what a file of this package writes to an output in another way than through shell.Tell, and counts its texts.
func outputFaults(t *testing.T, path string, src []byte) (faults []string, texts int) {
	t.Helper()
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, path, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	text := func(n ast.Node) string {
		var b strings.Builder
		if err := goprinter.Fprint(&b, set, n); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	output := func(e ast.Expr) bool {
		sel, ok := e.(*ast.SelectorExpr)
		return ok && (sel.Sel.Name == "out" || sel.Sel.Name == "err") && commands[text(sel.X)]
	}
	again := func(e ast.Expr) bool { return text(e) == "c" && file.Name.Name == "cli" } // a second name for the command
	for _, decl := range file.Decls {
		in := ""
		if f, ok := decl.(*ast.FuncDecl); ok {
			in = f.Name.Name
		}
		own := func(e ast.Expr) bool {
			if _, ok := e.(*ast.BasicLit); ok {
				return true
			}
			call, ok := e.(*ast.CallExpr)
			return ok && ownTexts[text(call.Fun)+"()"] || ownTexts[in+": "+text(e)] || text(e) == "usage"
		}
		var above []ast.Node
		ast.Inspect(decl, func(n ast.Node) bool {
			if n == nil {
				above = above[:len(above)-1]
				return true
			}
			var parent ast.Node
			if len(above) > 0 {
				parent = above[len(above)-1]
			}
			above = append(above, n)
			fault := func(why string) { faults = append(faults, fmt.Sprintf("%s: %s", set.Position(n.Pos()), why)) }
			switch n := n.(type) {
			case *ast.Field: // the receiver, or a parameter
				for _, name := range n.Names {
					if text(n.Type) == "*command" && !commands[name.Name] {
						fault("calls a command by another name than c, s or sub")
					}
				}
			case *ast.ValueSpec:
				if slices.ContainsFunc(n.Values, func(from ast.Expr) bool { return again(from) }) {
					fault("calls a command by another name than c, s or sub")
				}
			case *ast.AssignStmt:
				for i, from := range n.Rhs {
					call, ok := from.(*ast.CallExpr)
					if made := ok && (text(call.Fun) == "c.sub" || text(call.Fun) == "newCommand"); (made || again(from)) && !commands[text(n.Lhs[i])] {
						fault("calls a command by another name than c, s or sub")
					}
				}
			}
			if call, ok := n.(*ast.CallExpr); ok {
				switch fun := text(call.Fun); {
				case fun == "fmt.Print" || fun == "fmt.Printf" || fun == "fmt.Println" || fun == "print" || fun == "println":
					fault("prints past the outputs of the command")
				case fun == "shell.Own" && !own(call.Args[0]):
					fault("marks a text as Odin's own that is not a known one")
				case fun == "shell.Tell":
					texts++
				case strings.HasPrefix(fun, "fmt.Fprint"):
					if to := text(call.Args[0]); to != "w" && !output(call.Args[0]) {
						return true
					}
					for _, a := range call.Args[1:] {
						if !own(a) {
							fault("prints a value itself: use shell.Tell")
							break
						}
					}
				}
				return true
			}
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch sel.Sel.Name {
			case "Stdout", "Stderr":
				if text(sel.X) == "os" {
					fault("names an output of the process")
				}
			case "rawOut", "rawErr":
				if !rawPlaces[in] {
					fault("writes past the Screen")
				}
			case "out", "err":
				if !output(sel) {
					return true
				}
				switch p := parent.(type) {
				case *ast.CallExpr:
					fun := text(p.Fun)
					if fun == "shell.Tell" || strings.HasPrefix(fun, "fmt.Fprint") || writers[fun] || fun == "cmp.Or" && rawPlaces[in] {
						return true
					}
				case *ast.AssignStmt:
					if slices.Contains(p.Lhs, ast.Expr(sel)) || in == "quiet" && text(p) == "out := c.out" {
						return true
					}
				case *ast.SelectorExpr:
					if grand, ok := above[len(above)-3].(*ast.CallExpr); ok && text(grand) == "c.out.Write(list.Preset())" { // a file, as it is
						return true
					}
				}
				if in != "flush" {
					fault("gives an output away")
				}
			}
			return true
		})
	}
	return faults, texts
}

// Each text for an output goes through shell.Tell, which keeps what comes from elsewhere below the line that it is on. A print of its
// own holds Odin's words alone, or a log.
func TestTheOutputsAreWrittenInOnePlace(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	figures, err := filepath.Glob("../metrics/*.go") // they write the texts of ygg view metrics
	if err != nil || len(figures) == 0 {
		t.Fatal(figures, err)
	}
	files = append(files, figures...)
	seen := 0
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		faults, texts := outputFaults(t, path, src)
		seen += texts
		for _, f := range faults {
			t.Error(f)
		}
	}
	if seen < 150 {
		t.Errorf("%d texts seen: the test no longer sees them", seen)
	}
}

// The test above sees each of these.
func TestAnotherWayToWriteIsSeen(t *testing.T) {
	t.Parallel()
	for body, want := range map[string]int{
		`shell.Tell(c.err, "%v\n", err)`:                        0,
		`fmt.Fprint(c.err, "a\n", usage)`:                       0,
		`fmt.Fprintln(c.out, x)`:                                1,
		`fmt.Fprintf(w, "%s\n", x)`:                             1,
		`fmt.Println(x)`:                                        1,
		`fmt.Fprint(os.Stderr, "a")`:                            1,
		`w := os.Stdout`:                                        1,
		`fmt.Fprint(c.rawErr, "a")`:                             1,
		`c.err.Write(x)`:                                        1,
		`w := c.err`:                                            1,
		`var w io.Writer = c.out`:                               1,
		`cmd.Stdout, cmd.Stderr = c.out, c.err`:                 2,
		`io.WriteString(c.out, x)`:                              1,
		`func (c *command) f() {}`:                              0,
		`func (cmd *command) f() { fmt.Fprint(cmd.out, x) }`:    1,
		`do(func(other *command) { fmt.Fprint(other.out, x) })`: 1,
		`do(func(s *command) { fmt.Fprint(s.out, x) })`:         1,
		`other := c`:                                            1,
		`var other = c`:                                         1,
		`other := c.sub(ctx, w)`:                                1,
		`sub := c.sub(ctx, w)`:                                  0,
		`return c.err`:                                          1,
		`shell.Tell(c.err, "%s", shell.Own(x))`:                 1,
		`shell.Tell(c.err, "%s", shell.Own(err.Error()))`:       1,
		`fmt.Fprint(c.err, shell.Log(x))`:                       1,
		`shell.Tell(c.err, "%s", shell.Own(shell.Log(x)))`:      1,
		`shell.Tell(c.err, "%s", shell.Own(inItsCopy(place)))`:  0,
	} {
		src := "package cli\nfunc f() {\n" + body + "\n}\n"
		if strings.HasPrefix(body, "func (") {
			src = "package cli\n" + body
		}
		faults, _ := outputFaults(t, "made-up.go", []byte(src))
		if len(faults) != want {
			t.Errorf("%s: %q, want %d", body, faults, want)
		}
	}
}
