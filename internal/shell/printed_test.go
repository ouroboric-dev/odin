package shell

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// put matches a text that puts a value into a command, or after a flag, itself: a verb of a format there, or the end of a text
// that something is added to.
var put = regexp.MustCompile(`\bygg (?:run|view|graph|doctor|models|library|project|sandbox|dashboard|backlog)(?: [a-z-]+)* (?:%[svq]|$)` +
	`|\b(?:podman|npm|sudo|nvidia-ctk) (?:[a-z-]+ )*(?:%[svq]|$)` +
	`|(?:^|[^-\w])git (?:-C|--git-dir=|--git-dir|(?:rm|fetch|diff|show|branch|submodule|checkout|push|merge|revert|reset|clean|switch)(?: -[a-z-]+)*) ?(?:%[svq]|$)` +
	`|\brm -[a-z]+ (?:%[svq]|$)` +
	`|(?:^| |\()--?[A-Za-z][A-Za-z-]*[ =](?:%[svq]|$)`)

// quotes matches the quoting of a word for a shell, which this package alone does.
var quotes = regexp.MustCompile(`'\\''|\$'`)

// theirs matches what is no command for a person: the flag that a person gave, at the start of a refusal, and one argument of a
// program that Odin starts, or a line of a diff.
var theirs = regexp.MustCompile(`diff --git $|^--[a-z-]+ %[svq]|^--?[a-z-]+=(?:%[svq])?$`)

// others are the texts that match and give nobody a command, with what they do. Each is the whole of a string.
var others = map[string]string{
	"\nchecks:\n  unit: [sh, -c, \"test -f ":                           "is a file of a test's fixture",
	"could not start ygg run %s: %w":                                   "names the process that was started",
	"ygg run ":                                                         "begins a note in the tracker",
	"ygg run retry ":                                                   "is a note in the ledger",
	"%s holds the graph %s, so --graph %s can't find it":               "names the flag that a person gave",
	": the pack holds no graph, so --graph ":                           "names the flag that a person gave",
	"ygg backlog list: --stage %s is not a stage; the stages are %s\n": "names the flag that a person gave",
	"--set applies to a library graph (<library>/<graph>, a library of factory.yaml), and --graph %s is not one":     "names the flag that a person gave",
	"--library applies to a library graph (<library>/<graph>, a library of factory.yaml), and --graph %s is not one": "names the flag that a person gave",
	"ygg models %s: needs a model name\n%s":     "names the command that a person gave",
	"ygg models %s: unexpected argument %q\n%s": "names the command that a person gave",
	"ygg models %s: not available here\n":       "names the command that a person gave",
	"the model network %s is not internal (podman network inspect says %q): it must have no route out; run scripts/ygg-models.sh start": "tells what a process said",
	"The run index does not hold it: ygg dashboard workspace reindex adds the runs of ":                                                 "names a command with no value in it",
	"podman %s: %w":              "names the process that failed",
	"podman %s, rootless, at %s": "is a version",
}

// Every command that Odin prints for a person is made by Line. This reads the texts of the source and finds a value that a
// text puts into a command, or after a flag, itself. It does not find a command that is joined from words that are not in one
// text, one of the pages' scripts, or a placeholder in a text with no value.
func TestEveryPrintedCommandIsALine(t *testing.T) {
	t.Parallel()
	left := map[string]bool{}
	for o := range others {
		left[o] = true
	}
	files := 0
	for _, root := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || filepath.Dir(path) == "../../internal/shell" {
				return err
			}
			files++
			set := token.NewFileSet()
			file, err := parser.ParseFile(set, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				text, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Errorf("%s: %v", set.Position(lit.Pos()), err)
				}
				switch {
				case others[text] != "":
					delete(left, text)
				case quotes.MatchString(text):
					t.Errorf("%s quotes for a shell itself: %q", set.Position(lit.Pos()), text)
				case put.MatchString(text) && !theirs.MatchString(text):
					t.Errorf("%s puts a value into a command itself: %q", set.Position(lit.Pos()), text)
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files < 100 {
		t.Errorf("%d files read", files)
	}
	for o := range left {
		t.Errorf("no string is %q any more: take it off the list", o)
	}
}

func TestWhatPutsAValueIntoACommand(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"run: ygg run clean --project ", "ygg models load %s", "ygg run %s %s %s --project %s", "(git -C %s log)", "podman rm -f %s", "rm -r ",
		"sudo %s cdi", " --config %s", "git rm "} {
		if !put.MatchString(s) {
			t.Errorf("%q is not found", s)
		}
	}
}
