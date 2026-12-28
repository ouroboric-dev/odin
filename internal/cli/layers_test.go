package cli

import (
	"bytes"
	"context"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/layers"
	"github.com/ouroboric-dev/gungnir/schema"
)

const (
	layersHub  = "https://github.com/org/"
	layersUp   = schema.HierarchyFile
	layersBase = "standards/hvergelmir/baseline.yaml"
	layersExc  = "standards/urd/exceptions.yaml"
)

type layerFiles = map[string]string

// layerTree is the heads of the repositories of a test, in memory, by address.
type layerTree map[string]layerFiles

func (s layerTree) Read(_ context.Context, a schema.Address, _ string) (layers.Level, error) {
	files, ok := s[strings.TrimSuffix(a.String(), ".git")]
	if !ok {
		return layers.Level{}, fmt.Errorf("%s: it is not there", a)
	}
	l := layers.Level{Files: layers.Files{}, At: strings.Repeat("1", 40)}
	for path, text := range files {
		l.Files[path] = []byte(text)
	}
	return l, nil
}

// layerDay is the day of the tests, near its end in UTC.
var layerDay = time.Date(2026, 12, 25, 23, 0, 0, 0, time.UTC)

// layerPlace is a hierarchy.yaml.
func layerPlace(parent string, children ...string) string {
	text := "version: 1\n"
	if parent != "" {
		text += "parent: " + layersHub + parent + ".git\n"
	}
	if len(children) > 0 {
		text += "children:\n"
		for _, c := range children {
			text += "  - " + layersHub + c + ".git\n"
		}
	}
	return text
}

// layersAlone keeps the operator's settings and the variables of CI and of ygg out of a test.
func layersAlone(t *testing.T) (home string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, name := range []string{"GITHUB_REPOSITORY", "GITHUB_SERVER_URL", "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_SSH_COMMAND", "GIT_SSH", "YGG_HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME"} {
		t.Setenv(name, "") // so that the test puts it back
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func writeLayer(t *testing.T, dir string, files layerFiles) {
	t.Helper()
	for path, text := range files {
		at := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(at, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// layerCheckout makes the working tree of org/<name>, or of a repository with no remote in a folder of that name, and goes to a folder below its top.
func layerCheckout(t *testing.T, name string, remote bool, files layerFiles) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	writeLayer(t, dir, layerFiles{"CODEOWNERS": "* @org/team\n", "docs/deep/page.md": "a page\n"})
	writeLayer(t, dir, files)
	gitIn(t, dir, "init", "-q", "--template=")
	if remote {
		gitIn(t, dir, "remote", "add", "origin", layersHub+name+".git")
	}
	t.Chdir(filepath.Join(dir, "docs", "deep"))
	return dir
}

// layersWith runs ygg layers in the current folder, with the layers of s.
func layersWith(t *testing.T, s layers.Source, args ...string) (code int, out, errOut string) {
	t.Helper()
	return layersAt(t, layerDay, s, args...)
}

func layersAt(t *testing.T, now time.Time, s layers.Source, args ...string) (code int, out, errOut string) {
	t.Helper()
	var o, e bytes.Buffer
	c := newCommand(t.Context(), nil, &o, &e)
	c.layers = layers.Options{Source: s, Now: now}
	code = c.layersGroup(args)
	c.flush()
	return code, o.String(), e.String()
}

// serial: sets HOME and git's variables, and t.Chdir changes the process's folder.
func TestLayersCheck(t *testing.T) {
	layersAlone(t)
	limit := func(days string) string { return "images: {min_age_days: " + days + "}\n" }
	s := layerTree{
		layersHub + "top":  {layersUp: layerPlace("", "mid"), layersBase: limit("7")},
		layersHub + "mid":  {layersUp: layerPlace("top", "leaf"), layersBase: limit("14")},
		layersHub + "leaf": {layersUp: layerPlace("mid", "low")},
		layersHub + "low": {layersUp: layerPlace("leaf"), layersBase: limit("3"), ".pre-commit-config.yaml": "repos:\n  - repo: https://github.com/ouroboric-dev/gungnir\n" +
			"    rev: v0.1.0\n    hooks:\n      - id: check-layers\n        args: [--parent, org/leaf]\n"},
	}
	good := layerFiles{layersUp: layerPlace("mid"), layersBase: limit("21")}
	loose := layerFiles{layersUp: layerPlace("mid"), layersBase: limit("9")}
	parent := layerFiles{layersUp: layerPlace("mid", "low")}
	const chain = "; chain: top > mid > leaf\n"
	for _, c := range []struct {
		name, args string
		files      layerFiles
		noRemote   bool
		code       int
		out        []string // the parts of the output, which has nothing else when there is one
		err        string   // the first line on standard error
	}{
		{name: "nothing wrong", files: good, out: []string{"ygg layers: ok (0 warnings)" + chain}},
		{name: "a looser number", files: loose, code: 1,
			out: []string{"ygg layers: leaf:" + layersBase + ": images.min_age_days: 9 loosens 14 (mid)\nygg layers: 1 problem" + chain}},
		{name: "the right parent", args: "--parent org/mid", files: good, out: []string{"ygg layers: ok (0 warnings)" + chain}},
		{name: "the right parent, joined", args: "--parent=org/mid", files: good, out: []string{"ygg layers: ok (0 warnings)" + chain}},
		{name: "another parent", args: "--parent org/top", files: good, code: 1,
			out: []string{"ygg layers: leaf:" + layersUp + ": the parent is https://github.com/org/mid.git, and --parent wants https://github.com/org/top", "ygg layers: 1 problem" + chain}},
		{name: "the tree below is not checked", files: parent, out: []string{"ygg layers: ok (0 warnings)" + chain}},
		{name: "the tree below", args: "--children", files: parent, code: 1,
			out: []string{"ygg layers: low:" + layersBase + ": images.min_age_days: 3 loosens 14 (mid)\nygg layers: 1 problem" + chain}},
		{name: "a layer that is not there", files: layerFiles{layersUp: layerPlace("gone")}, code: 2, err: "ygg layers: https://github.com/org/gone.git: it is not there"},
		{name: "no address", files: good, noRemote: true, code: 2, err: "ygg layers: the address of this repository is not known: set GITHUB_REPOSITORY or the remote origin"},
	} {
		t.Run(c.name, func(t *testing.T) {
			layerCheckout(t, "leaf", !c.noRemote, c.files)
			code, out, errOut := layersWith(t, s, append([]string{"check"}, strings.Fields(c.args)...)...)
			if code != c.code {
				t.Errorf("exit %d, want %d", code, c.code)
			}
			for _, part := range c.out {
				if !strings.Contains(out, part) || len(c.out) == 1 && !strings.HasPrefix(out, part) {
					t.Errorf("the output lacks %q:\n%s", part, out)
				}
			}
			if len(c.out) == 0 && out != "" {
				t.Errorf("standard output: %s", out)
			}
			if first, _, _ := strings.Cut(errOut, "\n"); first != c.err {
				t.Errorf("standard error %q, want the first line %q", errOut, c.err)
			}
			if strings.Contains(out+errOut, "repo ") || strings.Contains(out+errOut, "-repo") {
				t.Errorf("a message names an option that there is not:\n%s%s", out, errOut)
			}
		})
	}

	layerCheckout(t, "leaf", true, good)
	for _, args := range []string{"--repo org/leaf", "--repo=org/leaf", "--parent", "--parent mid", "--parent=", "--parent org/mid --parent org/mid", "--children=maybe", "--children=false", "--children --children", "--project .", "--today=2020-01-01", ".", "--children ."} {
		code, out, errOut := layersWith(t, s, append([]string{"check"}, strings.Fields(args)...)...)
		if code != ExitRefused || out != "" || !strings.HasPrefix(errOut, "ygg layers: ") || !strings.HasSuffix(errOut, groupHelp("layers")) || strings.Contains(errOut, "-repo") {
			t.Errorf("check %s: exit %d, %q, %q", args, code, out, errOut)
		}
	}
	for _, sub := range []string{"check", "show"} {
		if code, out, errOut := layersWith(t, s, sub, "--help"); code != ExitDone || out != groupHelp("layers") || errOut != "" {
			t.Errorf("%s --help: exit %d, %q, %q", sub, code, out, errOut)
		}
	}
}

// layerException is a record of urd/exceptions.yaml.
func layerException(id, scope, date, expires string) string {
	return "- {id: " + id + ", rule: TO-AA-01, scope: " + scope + ", what: a, why: b, approved_by: c, date: " + date + ", expires: " + expires + "}\n"
}

// threeLayers is a chain of three, and the files of its last repository.
func threeLayers() (layerTree, layerFiles) {
	return layerTree{
			layersHub + "top": {layersUp: layerPlace("", "mid", "other"), layersBase: "images: {min_age_days: 7, pinned: [go, node]}\n",
				"standards/names.md": "## TO-AA-01 (MUST) Names say what a thing is\n\ntext\n\n## TO-AA-02 (MAY) A `title` with <marks>\n",
				layersExc: layerException("EX-2026-001", `["*"]`, "2026-12-25", "2026-12-25") + layerException("EX-2026-002", "[mid, leaf]", "2026-01-01", `"2027-06-12"`) +
					layerException("EX-2026-003", "[other]", "2026-01-01", "2027-06-12") + layerException("EX-2026-004", `["*"]`, "2026-12-26", "2027-06-12")},
			layersHub + "mid": {layersUp: layerPlace("top", "leaf"), layersBase: "images: {min_age_days: 14, pinned: [go, node, python]}\nowner: {name: a team, since: 2026-12-25}\n",
				"standards/more.md": "## MI-AA-01 (SHOULD) Second\n",
				layersExc:           strings.ReplaceAll(layerException("EX-2026-005", `["*"]`, "2026-01-01", "2026-12-24"), "TO-AA", "MI-AA")},
			layersHub + "other": {layersUp: layerPlace("top")},
			layersHub + "gone":  {layersUp: layerPlace("absent")},
		}, layerFiles{layersUp: layerPlace("mid"), layersBase: "images: {min_age_days: 14, pinned: [go, node, python, {name: rust, from: 2026-12-25}]}\nowner: {name: a team, since: 2026-12-25}\n",
			"standards/notes/list.yaml": "[one, two]\n"}
}

// serial: sets HOME and git's variables, and t.Chdir changes the process's folder.
func TestLayersShow(t *testing.T) {
	layersAlone(t)
	s, leaf := threeLayers()
	golden := read(t, filepath.Join("testdata", "golden", "layers-show.txt"))
	t.Run("a chain of three", func(t *testing.T) {
		layerCheckout(t, "leaf", true, leaf)
		code, out, errOut := layersWith(t, s, "show")
		if code != ExitDone || out != golden || errOut != "" {
			t.Errorf("exit %d, standard error %q, and this is not the golden file:\n%s", code, errOut, out)
		}
	})
	t.Run("a day is one in UTC", func(t *testing.T) {
		layerCheckout(t, "leaf", true, leaf)
		for _, now := range []time.Time{ // each is 2026-12-25 in UTC, and another day where it is
			layerDay.In(time.FixedZone("ahead", 9*3600)),
			time.Date(2026, 12, 25, 1, 0, 0, 0, time.UTC).In(time.FixedZone("behind", -5*3600)),
		} {
			if code, out, _ := layersAt(t, now, s, "show"); code != ExitDone || out != golden {
				t.Errorf("show on %s: exit %d, and this is not the golden file:\n%s", now, code, out)
			}
			want := "ygg layers: mid:" + layersExc + ": warning: EX-2026-005: expired after 2026-12-24\nygg layers: ok (1 warning); chain: top > mid > leaf\n"
			if code, out, _ := layersAt(t, now, s, "check"); code != ExitDone || out != want {
				t.Errorf("check on %s: exit %d:\n%s", now, code, out)
			}
		}
	})
	t.Run("nothing to show", func(t *testing.T) {
		layerCheckout(t, "lone folder", false, nil)
		code, out, errOut := layersWith(t, s, "show")
		if want := "chain\n  \"lone folder\"  address not known  working tree\n\nrules\n  none\n\ndata\n  none\n\nexceptions in force\n  none\n"; code != ExitDone || out != want || errOut != "" {
			t.Errorf("exit %d, %q:\n%s", code, errOut, out)
		}
	})
	t.Run("no address", func(t *testing.T) {
		layerCheckout(t, "top", false, s[layersHub+"top"])
		code, out, _ := layersWith(t, s, "show")
		want := "exceptions in force\n" +
			"  EX-2026-001  TO-AA-01  (top)  last day 2026-12-25  scope *\n" +
			"  EX-2026-002  TO-AA-01  (top)  last day 2027-06-12  scope mid, leaf\n" +
			"  EX-2026-003  TO-AA-01  (top)  last day 2027-06-12  scope other\n"
		if code != ExitDone || !strings.HasSuffix(out, want) {
			t.Errorf("exit %d, and the end is not\n%s:\n%s", code, want, out)
		}
	})
	t.Run("the check finds problems", func(t *testing.T) {
		files := layerFiles{"standards/bad.md": "## TO-AA-01 (MUST) Again\n", "standards/broken.yaml": "a: [\n"}
		for path, text := range leaf {
			files[path] = text
		}
		layerCheckout(t, "leaf", true, files)
		code, out, _ := layersWith(t, s, "show")
		if code != ExitDone || !strings.HasSuffix(out, "\n\n2 problems: ygg layers check says which\n") || !strings.Contains(out, "TO-AA-01 (MUST) Names say what a thing is\n") || strings.Contains(out, "Again") {
			t.Errorf("exit %d:\n%s", code, out)
		}
	})
	t.Run("not all could be checked", func(t *testing.T) {
		files := layerFiles{layersUp: layerPlace("", "nowhere"), "standards/names.md": "## TO-AA-01 (MUST) One\n", layersExc: layerException("EX-2026-001", "[far]", "2026-01-01", "2027-01-01")}
		layerCheckout(t, "leaf", true, files)
		code, out, errOut := layersWith(t, s, "show")
		if code != ExitDone || !strings.HasSuffix(out, "\n\n0 problems, and not all could be checked: ygg layers check says which\n") || errOut != "" {
			t.Errorf("exit %d, %q:\n%s", code, errOut, out)
		}
	})
}

// show leaves out each exception that the check reports, and no other. It knows them by the form of Gungnir's messages, "<ID>: ...", at
// the file of the layer. So this compares it with the exit code of the check, which does not hang on that form, for each kind of
// fault: a pin of Gungnir that words them in another way fails here.
//
// serial: sets HOME and git's variables, and t.Chdir changes the process's folder.
func TestLayersShowNoFaultyException(t *testing.T) {
	layersAlone(t)
	const start = "- {id: EX-2026-010, rule: RULE, scope: "
	const texts, days = ", what: a, why: b, approved_by: c", ", date: 2026-01-01, expires: 2027-01-01}\n"
	const all = `["*"]` + texts + days
	kinds := []struct {
		name, record string
		faulty       bool
	}{
		{"no fault", start + all, false},
		{"days in quotes", start + `["*"]` + texts + `, date: "2026-01-01", expires: "2027-01-01"}` + "\n", false},
		{"no mapping", "- EX-2026-010\n", true},
		{"no ID", "- {rule: RULE, scope: " + all, true},
		{"an empty ID", `- {id: "", rule: RULE, scope: ` + all, true},
		{"an ID that is a number", "- {id: 14, rule: RULE, scope: " + all, true},
		{"a short ID", "- {id: EX-1, rule: RULE, scope: " + all, true},
		{"an ID in small letters", "- {id: ex-2026-010, rule: RULE, scope: " + all, true},
		{"an ID with more digits", "- {id: EX-2026-0010, rule: RULE, scope: " + all, true},
		{"an ID with a line break", `- {id: "EX-2026-010\n", rule: RULE, scope: ` + all, true},
		{"an ID that does not show", `- {id: "EX-2026-010\u202e", rule: RULE, scope: ` + all, true},
		{"the same ID twice", start + all + start + all, true},
		{"no rule", "- {id: EX-2026-010, scope: " + all, true},
		{"an empty rule", `- {id: EX-2026-010, rule: "", scope: ` + all, true},
		{"a rule of another layer", "- {id: EX-2026-010, rule: OTHER, scope: " + all, true},
		{"a rule of no layer", "- {id: EX-2026-010, rule: NO-AA-01, scope: " + all, true},
		{"a rule that only looks the same", `- {id: EX-2026-010, rule: "RULE\u202e", scope: ` + all, true},
		{"a rule that is a list", "- {id: EX-2026-010, rule: [RULE], scope: " + all, true},
		{"no scope", "- {id: EX-2026-010, rule: RULE" + texts + days, true},
		{"an empty scope", start + "[]" + texts + days, true},
		{"a scope that is a text", start + `"*"` + texts + days, true},
		{"a scope that mixes * with a name", start + `["*", leaf]` + texts + days, true},
		{"a scope with a number", start + `["*", 14]` + texts + days, true},
		{"a scope with a name that is not below", start + "[leaf, nowhere]" + texts + days, true},
		{"nobody approved it", start + `["*"], what: a, why: b` + days, true},
		{"an empty text approved it", start + `["*"], what: a, why: b, approved_by: ""` + days, true},
		{"a space approved it", start + `["*"], what: a, why: b, approved_by: " "` + days, true},
		{"a name that does not show approved it", start + `["*"], what: a, why: b, approved_by: "\u200b\u3164"` + days, true},
		{"a list approved it", start + `["*"], what: a, why: b, approved_by: [c]` + days, true},
		{"it does not say what", start + `["*"], why: b, approved_by: c` + days, true},
		{"it does not say why", start + `["*"], what: a, approved_by: c` + days, true},
		{"a field that there is not", start + `["*"], owner: d` + texts + days, true},
		{"no first day", start + `["*"]` + texts + ", expires: 2027-01-01}\n", true},
		{"no last day", start + `["*"]` + texts + ", date: 2026-01-01}\n", true},
		{"a last day that is none", start + `["*"]` + texts + ", date: 2026-01-01, expires: never}\n", true},
		{"a first day in another form", start + `["*"]` + texts + ", date: 2026-01-01T00:00:00Z, expires: 2027-01-01}\n", true},
		{"a last day in another form", start + `["*"]` + texts + `, date: 2026-01-01, expires: "2027-01-01T00:00:00Z"}` + "\n", true},
		{"a last day before the first", start + `["*"]` + texts + ", date: 2026-01-01, expires: 2025-12-31}\n", true},
	}
	rules := map[string]string{"top": "TO-AA-01", "mid": "MI-AA-01", "leaf": "LE-AA-01"}
	places := map[string]string{"top": layerPlace("", "mid"), "mid": layerPlace("top", "leaf"), "leaf": layerPlace("mid")}
	for _, at := range []struct {
		holder, other string
		noAddress     bool
	}{{holder: "top", other: "mid"}, {holder: "mid", other: "top"}, {holder: "leaf", other: "mid"}, {holder: "leaf", other: "mid", noAddress: true}} {
		s := layerTree{}
		for name, rule := range rules {
			s[layersHub+name] = layerFiles{layersUp: places[name], "standards/own.md": "## " + rule + " (MUST) One\n"}
		}
		own := s[layersHub+"leaf"]
		end := "  last day 2027-01-01\n"
		if at.noAddress { // then it has no parent
			own = layerFiles{"standards/own.md": own["standards/own.md"]}
			end = "  last day 2027-01-01  scope *\n"
		}
		dir := layerCheckout(t, "leaf", !at.noAddress, own)
		in := func(id string) string { return "  " + id + "  " + rules[at.holder] + "  (" + at.holder + ")" + end }
		for _, kind := range kinds {
			name := fmt.Sprintf("%s, in %s, no address %t", kind.name, at.holder, at.noAddress)
			good := strings.Replace(start, "010", "001", 1) + all
			file := layerFiles{layersExc: strings.NewReplacer("RULE", rules[at.holder], "OTHER", rules[at.other]).Replace(good + kind.record)}
			want, wantCode := in("EX-2026-001"), 1
			if !kind.faulty {
				want, wantCode = want+in("EX-2026-010"), 0
			}
			if at.holder == "leaf" {
				writeLayer(t, dir, file)
			} else {
				s[layersHub+at.holder][layersExc] = file[layersExc]
			}
			if code, out, errOut := layersWith(t, s, "check"); code != wantCode || errOut != "" {
				t.Errorf("%s: the check gives exit %d, want %d:\n%s%s", name, code, wantCode, out, errOut)
			}
			code, out, _ := layersWith(t, s, "show")
			if _, part, _ := strings.Cut(out, "\nexceptions in force\n"); code != ExitDone || !strings.HasPrefix(part+"\n", want+"\n") {
				t.Errorf("%s: exit %d, and these are in force:\n%swant\n%s", name, code, part, want)
			}
		}
	}

	// Two layers with one name are told apart: the ID of the upper one is good, and that of the lower one is there twice.
	const other = "https://github.com/other/top"
	record := strings.Replace(start, "RULE", "TO-AA-01", 1) + all
	s := layerTree{
		layersHub + "top": {layersUp: "version: 1\nchildren: [" + other + "]\n", "standards/own.md": "## TO-AA-01 (MUST) One\n", layersExc: record},
		other:             {layersUp: layerPlace("top", "leaf"), "standards/own.md": "## MI-AA-01 (MUST) Two\n", layersExc: strings.Replace(record, "TO-AA", "MI-AA", 1)},
	}
	layerCheckout(t, "leaf", true, layerFiles{layersUp: "version: 1\nparent: " + other + "\n"})
	code, out, _ := layersWith(t, s, "show")
	if want := "\nexceptions in force\n  EX-2026-010  TO-AA-01  (github.com/org/top)  last day 2027-01-01\n\n1 problem: "; code != ExitDone || !strings.Contains(out, want) {
		t.Errorf("two layers with one name: exit %d:\n%s", code, out)
	}

	// A repository below a layer may have the layer's own name under another owner: the scope means that one, not the layer.
	const below = "https://github.com/other/leaf"
	layerCheckout(t, "leaf", true, layerFiles{layersUp: "version: 1\nchildren: [" + below + "]\n", "standards/own.md": "## TO-AA-01 (MUST) One\n",
		layersExc: strings.Replace(start, "RULE", "TO-AA-01", 1) + `["leaf"]` + texts + days})
	s = layerTree{below: {layersUp: "version: 1\nparent: https://github.com/org/leaf\n"}}
	if code, out, errOut := layersWith(t, s, "check"); code != ExitDone {
		t.Errorf("the check of a scope that names one below with the layer's own name: exit %d:\n%s%s", code, out, errOut)
	}
	if code, out, _ := layersWith(t, s, "show"); code != ExitDone || !strings.HasSuffix(out, "\nexceptions in force\n  none\n") {
		t.Errorf("a scope that names one below with the layer's own name: exit %d:\n%s", code, out)
	}
}

// serial: sets HOME and git's variables, and t.Chdir changes the process's folder.
func TestLayersShowRefuses(t *testing.T) {
	layersAlone(t)
	s, leaf := threeLayers()
	for _, c := range []struct {
		parent, want string
	}{
		{"nowhere", "ygg layers: https://github.com/org/nowhere.git: it is not there\n"},
		{"gone", "ygg layers: https://github.com/org/absent.git: it is not there\n"},
	} {
		layerCheckout(t, "leaf", true, layerFiles{layersUp: layerPlace(c.parent)})
		if code, out, errOut := layersWith(t, s, "show"); code != ExitRefused || out != "" || errOut != c.want {
			t.Errorf("under %s: exit %d, %q, %q", c.parent, code, out, errOut)
		}
	}
	layerCheckout(t, "leaf", true, leaf)
	for _, arg := range []string{"--children", "--parent=org/mid", "--repo=org/leaf", "."} {
		if code, out, errOut := layersWith(t, s, "show", arg); code != ExitRefused || out != "" || errOut != "ygg layers: show takes no argument\n"+groupHelp("layers") {
			t.Errorf("show %s: exit %d, %q, %q", arg, code, out, errOut)
		}
	}
	t.Chdir(t.TempDir())
	if code, out, errOut := layersWith(t, s, "show"); code != ExitRefused || out != "" || !strings.HasPrefix(errOut, "ygg layers: ") || !strings.HasSuffix(errOut, groupHelp("layers")) {
		t.Errorf("in no repository: exit %d, %q, %q", code, out, errOut)
	}
}

// Two values that differ for the check are printed in two ways, as an entry of a list, as the value of a key and inside JSON.
//
// serial: sets HOME and git's variables, and t.Chdir changes the process's folder.
func TestLayersShowEscapes(t *testing.T) {
	layersAlone(t)
	values := []struct{ yaml, want string }{
		{`14`, `14`}, {`"14"`, `"14"`}, {`-1.5`, `-1.5`}, {`"-1.5"`, `"-1.5"`}, {`"1e3"`, `"1e3"`}, {`"0x1f"`, `"0x1f"`}, {`1.2.3`, `1.2.3`},
		{`true`, `true`}, {`"true"`, `"true"`}, {`false`, `false`}, {`"false"`, `"false"`}, {`null`, `null`}, {`"null"`, `"null"`}, {`truely`, `truely`},
		{`"~"`, `"~"`}, {`"True"`, `"True"`}, {`"NULL"`, `"NULL"`}, {`"99999999999999999999"`, `"99999999999999999999"`}, {`"1e999"`, `"1e999"`}, {`"0xffffffffffffffffff"`, `"0xffffffffffffffffff"`},
		{`2026-12-25`, `2026-12-25`}, {`"2026-12-25"`, `"2026-12-25"`},
		{`""`, `""`}, {`'""'`, `"\"\""`}, {`'"a"'`, `"\"a\""`}, {`a`, `a`}, {`" a"`, `" a"`}, {`a "b" c`, `a "b" c`},
		{`'["a"]'`, `"[\"a\"]"`}, {`'{"a":1}'`, `"{\"a\":1}"`}, {`'[]'`, `"[]"`}, {`'{}'`, `"{}"`}, {`'a (top)'`, `a (top)`}, {`'a  (top)'`, `"a  (top)"`}, {`'a: 14  (top)'`, `"a: 14  (top)"`},
		{`"\u202e"`, `\u202e`}, {`'\u202e'`, `"\\u202e"`}, {`"\e[2K"`, `\u001b[2K`}, {`"a\nb"`, `a\u000ab`}, {`'a\u000ab'`, `"a\\u000ab"`}, {`"a\\\nb"`, `"a\\\u000ab"`}, {`"\U000E0001"`, `\udb40\udc01`},
	}
	nested := []struct{ yaml, want string }{ // entries of a list
		{`["a"]`, `["a"]`}, {`[14, "14", null]`, `[14,"14",null]`}, {`{b: "\u202e", a: [true]}`, `{"a":[true],"b":"\u202e"}`}, {`{b: '\u202e', a: [true]}`, `{"a":[true],"b":"\\u202e"}`},
		{`{d: 2026-12-25}`, `{"d":2026-12-25}`}, {`{d: "2026-12-25"}`, `{"d":"2026-12-25"}`}, {`[]`, `[]`}, {`{}`, `{}`}, {`{"a\nb": 1}`, `{"a\u000ab":1}`}, {`{'a\nb': 1}`, `{"a\\nb":1}`},
	}
	keys := []struct{ yaml, want string }{
		{`{a: {b: 1}}`, "a.b: 1"}, {`{"a.b": 1}`, `"a.b": 1`}, {`{"a: 1": 1}`, `"a: 1": 1`}, {`{"\u202e": 1}`, `"\u202e": 1`}, {`{'\u202e': 1}`, `"\\u202e": 1`}, {`{"": 1}`, `"": 1`}, {`{a/b_c-1: 1}`, `a/b_c-1: 1`},
		{`{a: {}}`, "a: {}"}, {`{a: []}`, "a: []"}, {`{a: '{}'}`, `a: "{}"`},
	}
	files := layerFiles{"standards/a\x1b[2K\nb.yaml": "one: 1\n", `standards/a\u001bb.yaml`: "two: 2\n", "standards/a.md": "## TO-AA-01 (MUST) A \x1b[2K and \u202e\n\n## TO-AA-02 (MUST) A \\u202e\n", "standards/scalar.yaml": "'a: 1'\n",
		layersExc: layerException(`"EX\e\u202e"`, `["*"]`, "2026-01-01", "2027-01-01")}
	wants := []string{"    TO-AA-01 (MUST) A \\u001b[2K and \\u202e\n", "    TO-AA-02 (MUST) \"A \\\\u202e\"\n", "  standards/scalar.yaml: a: 1  (leaf)\n",
		"\n  standards/a\\u001b[2K\\u000ab.yaml\n    one: 1  (leaf)\n", "\n  \"standards/a\\\\u001bb.yaml\"\n    two: 2  (leaf)\n",
		"\nexceptions in force\n  none\n\n1 problem: "}
	list, seen := "", map[string]string{}
	for n, v := range values {
		files["standards/keys.yaml"] += fmt.Sprintf("k%d: %s\n", n, v.yaml)
		wants = append(wants, fmt.Sprintf("    k%d: %s  (leaf)\n", n, v.want))
	}
	for _, v := range append(values, nested...) {
		list += "- " + v.yaml + "\n"
		wants = append(wants, "    - "+v.want+"  (leaf)\n")
		if first, twice := seen[v.want]; twice {
			t.Errorf("%s and %s are both printed as %s", first, v.yaml, v.want)
		}
		seen[v.want] = v.yaml
	}
	files["standards/list.yaml"] = list
	for n, k := range keys {
		files[fmt.Sprintf("standards/key%d.yaml", n)] = k.yaml + "\n"
		wants = append(wants, fmt.Sprintf("  standards/key%d.yaml\n    %s  (leaf)\n", n, k.want))
	}
	layerCheckout(t, "leaf", true, files)
	code, out, errOut := layersWith(t, layerTree{}, "show")
	if code != ExitDone || errOut != "" {
		t.Errorf("exit %d, %q", code, errOut)
	}
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Errorf("the output lacks %q", want)
		}
	}
	if strings.ContainsAny(out, "\x1b\u202e") {
		t.Errorf("a character that a terminal acts on: %q", out)
	}
	if t.Failed() {
		t.Log(out)
	}

	// The check reports a record with such an ID or such a rule, and one that has expired. What is printed does not lean on that. A
	// problem that begins with an ID and is of another file or layer, such as one of a key in a data file, is not of the exception. One
	// that is a warning is.
	var said bytes.Buffer
	c := newCommand(t.Context(), nil, &said, &said)
	records := strings.Replace(layerException(`"EX\e\n\u202e"`, `["a\n b"]`, "2026-01-01", "2027-01-01"), "TO-AA-01", `"TO\e\n\u202e"`, 1) + layerException("EX-2026-001", "[b]", "2026-12-25", "2026-12-25") +
		layerException("EX-2026-002", "[b]", "2026-01-01", "2026-12-24") + layerException("EX-2026-003", "[b]", "2026-12-26", "2027-01-01") +
		layerException("EX-2026-004", "[b]", "2026-01-01", "2027-01-01")
	c.showExceptions(&layers.Result{Chain: []layers.Level{{Name: "leaf", Files: layers.Files{layersExc: []byte(records)}}}, Problems: []layers.Problem{
		{Level: "leaf", Where: layersBase, Message: "EX-2026-001: 1 differs from 2 (top)"}, {Level: "top", Where: layersExc, Message: "EX-2026-001: missing field what"},
		{Level: "leaf", Where: layersExc, Message: "EX-2026-004: missing field what", Warning: true},
	}}, layerDay)
	c.flush()
	if want := "\nexceptions in force\n  EX\\u001b\\u000a\\u202e  TO\\u001b\\u000a\\u202e  (leaf)  last day 2027-01-01  scope \"a\\u000a b\"\n" +
		"  EX-2026-001  TO-AA-01  (leaf)  last day 2026-12-25  scope b\n"; said.String() != want {
		t.Errorf("records that the check did not report:\n%q\nwant\n%q", said.String(), want)
	}

	// The names of the layers: that of a folder, and one of an address, which may hold a backslash but no character that does not print.
	own := layerFiles{"standards/a.md": "## TO-AA-01 (MUST) One\n", "standards/a.yaml": "a: 1\n", layersExc: layerException("EX-2026-001", `["*"]`, "2026-01-01", "2027-01-01")}
	end := func(name string) string {
		return "\n\nrules\n  " + name + "\n    TO-AA-01 (MUST) One\n\ndata\n  standards/a.yaml\n    a: 1  (" + name + ")\n\nexceptions in force\n  EX-2026-001  TO-AA-01  (" + name + ")  last day 2027-01-01"
	}
	layerCheckout(t, "a \x1b[2K\n\u202e", false, own)
	const folder = `"a \u001b[2K\u000a\u202e"`
	if _, out, _ := layersWith(t, layerTree{}, "show"); out != "chain\n  "+folder+"  address not known  working tree"+end(folder)+"  scope *\n" {
		t.Errorf("a folder with such a name:\n%q", out)
	}
	own[layersUp] = "version: 1\nchildren: [" + layersHub + "leaf]\n"
	layerCheckout(t, "leaf", true, layerFiles{layersUp: "version: 1\nparent: 'https://github.com/org/a\\u202e'\n"})
	const address = `"a\\u202e"`
	want := "chain\n  " + address + `  "https://github.com/org/a\\u202e"  ` + strings.Repeat("1", 40) + "\n  leaf        https://github.com/org/leaf.git    working tree" + end(address) + "\n"
	if _, out, _ := layersWith(t, layerTree{layersHub + `a\u202e`: own}, "show"); out != want {
		t.Errorf("an address with a backslash:\n%q\nwant\n%q", out, want)
	}
}

// serial: sets HOME and git's variables, and t.Chdir changes the process's folder.
func TestLayersReadNoConfig(t *testing.T) {
	home := layersAlone(t)
	dir := layerCheckout(t, "leaf", true, layerFiles{"standards/a.md": "## TO-AA-01 (MUST) One\n"})
	gitIn(t, dir, "add", "CODEOWNERS")
	before := gitIn(t, dir, "status", "--porcelain=v2", "--untracked-files=all", "--ignored")
	index := read(t, filepath.Join(dir, ".git", "index"))
	for sub, want := range map[string]string{"check": "ygg layers: ok (0 warnings); chain: leaf\n", "show": "    TO-AA-01 (MUST) One\n"} {
		if code, out, errOut := ygg(t, "layers", sub); code != ExitDone || !strings.Contains(out, want) || errOut != "" {
			t.Errorf("%s: exit %d, %q, %q", sub, code, out, errOut)
		}
	}
	if read(t, filepath.Join(dir, ".git", "index")) != index {
		t.Error("the index changed")
	}
	if after := gitIn(t, dir, "status", "--porcelain=v2", "--untracked-files=all", "--ignored"); after != before {
		t.Errorf("the repository changed:\n%s\n%s", before, after)
	}
	if made, err := os.ReadDir(home); err != nil || len(made) != 0 {
		t.Errorf("%d files in the home folder, error %v", len(made), err)
	}
}

// layerHost serves repositories on 127.0.0.1, where git's settings send https://github.com/. A request for a pack has no answer.
type layerHost struct {
	root       string
	hung, left chan struct{} // such a request came, and its connection ended
}

func newLayerHost(t *testing.T) *layerHost {
	t.Helper()
	program, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatal(err)
	}
	h := &layerHost{root: t.TempDir(), hung: make(chan struct{}, 9), left: make(chan struct{}, 9)}
	backend := &cgi.Handler{Path: filepath.Join(strings.TrimSpace(string(program)), "git-http-backend"),
		Env: []string{"GIT_PROJECT_ROOT=" + h.root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}, Stderr: io.Discard}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return
		}
		if bytes.Contains(body, []byte("command=fetch")) {
			h.hung <- struct{}{}
			<-r.Context().Done()
			h.left <- struct{}{}
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { server.CloseClientConnections(); server.Close() })
	at := t.TempDir()
	writeLayer(t, at, layerFiles{"ca.pem": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})),
		"config": "[http]\n\tsslCAInfo = " + filepath.Join(at, "ca.pem") + "\n[url \"" + server.URL + "/\"]\n\tinsteadOf = https://github.com/\n"})
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(at, "config"))
	return h
}

// commit makes the bare repository org/<name>.
func (h *layerHost) commit(t *testing.T, name string, files layerFiles) {
	t.Helper()
	dir := filepath.Join(h.root, "org", name+".git")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "init", "-q", "--bare", "--template=", "-b", "trunk")
	gitIn(t, dir, "config", "uploadpack.allowFilter", "true")
	var in bytes.Buffer
	in.WriteString("commit refs/heads/trunk\ncommitter t <t@example.com> 1 +0000\ndata 0\n")
	for path, text := range files {
		fmt.Fprintf(&in, "M 100644 inline %s\ndata %d\n%s\n", path, len(text), text)
	}
	cmd := exec.Command("git", "-C", dir, "fast-import", "--quiet")
	cmd.Stdin = &in
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

// The program is built, since the signal is one to a process: no git and no folder is left of it.
//
// serial: sets HOME and git's variables, and t.Chdir changes the process's folder.
func TestLayersInterrupted(t *testing.T) {
	program := filepath.Join(t.TempDir(), "ygg")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", program, "../../cmd/ygg")
	build.Env = append(os.Environ(), "GOPROXY=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	layersAlone(t)
	h := newLayerHost(t)
	h.commit(t, "top", layerFiles{layersUp: layerPlace("", "leaf")})
	layerCheckout(t, "leaf", true, layerFiles{layersUp: layerPlace("top")})
	for n, stop := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		sub := []string{"check", "show"}[n/3]
		temporary := t.TempDir()
		cmd := exec.Command(program, "layers", sub)
		cmd.Env = append(os.Environ(), "TMPDIR="+temporary)
		var out, errOut bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errOut
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		ended := make(chan struct{})
		go func() { _ = cmd.Wait(); close(ended) }()
		wait := func(what string, c <-chan struct{}) {
			t.Helper()
			select {
			case <-c:
			case <-time.After(30 * time.Second):
				_ = cmd.Process.Kill()
				<-ended
				t.Fatalf("%s, %s: %s\n%s%s", sub, stop, what, out.String(), errOut.String())
			}
		}
		wait("no fetch came", h.hung)
		if folders, err := os.ReadDir(temporary); err != nil || len(folders) == 0 {
			t.Errorf("%s: no temporary folder, error %v", sub, err)
		}
		if err := cmd.Process.Signal(stop); err != nil {
			t.Fatal(err)
		}
		wait("git still runs", h.left)
		wait("it did not end", ended)
		if code := cmd.ProcessState.ExitCode(); code != ExitRefused || out.String() != "" || errOut.String() != "ygg layers: it was stopped before the check ended\n" {
			t.Errorf("%s, %s: exit %d, %q, %q", sub, stop, code, out.String(), errOut.String())
		}
		if folders, err := os.ReadDir(temporary); err != nil || len(folders) != 0 {
			t.Errorf("%s, %s: %d temporary folders are left, error %v", sub, stop, len(folders), err)
		}
	}
}
