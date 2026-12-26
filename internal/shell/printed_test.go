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

// value is what stands for a value in a text: a verb of a format, also between quote marks, or the end of the text, that something
// is added to.
const value = `["']?(?:%(?:\[\d+\])?[svq]|$)`

// put matches a text that puts a value into a command, or after a flag, itself.
var put = regexp.MustCompile(`\bygg (?:run|view|graph|doctor|models|library|project|sandbox|dashboard|backlog)(?: [a-z-]+)* ` + value +
	`|\b(?:podman|npm|sudo|nvidia-ctk) (?:[a-z-]+ )*` + value +
	`|(?:^|[^-\w])git (?:-C|--git-dir=|--git-dir|(?:rm|fetch|diff|show|branch|submodule|checkout|push|merge|revert|reset|clean|switch)(?: -[a-z-]+)*) ?` + value +
	`|\brm (?:-[a-z-]+ )*` + value +
	`|(?:^| |\()--?[A-Za-z][A-Za-z-]*[ =]` + value)

// before matches a text that ends in a flag or in a command that changes something, for a value that is printed after it.
var before = regexp.MustCompile(`(?:^| |\()(?:--[a-z][a-z-]*|rm(?: -[a-z-]+)*|podman(?: [a-z-]+)+|ygg (?:run|view|models|library)(?: [a-z-]+)+)$`)

// quotes matches the quoting of a word for a shell, which this package alone does.
var quotes = regexp.MustCompile(`'\\''|\$'`)

// theirs matches what is no command for a person: the flag that a person gave, at the start of a refusal, and one argument of a
// program that Odin starts, or a line of a diff.
var theirs = regexp.MustCompile(`diff --git $|^--?[a-z-]+=(?:%[svq])?$`)

// others are the texts that match and give nobody a command: by file, by what they do, each the whole of a string.
var others = map[string]map[string][]string{
	"cmd/impeccable-fixture/main.go": {
		"names the flag that a person gave": {
			"--last-visit %q: want NAME=DURATION, such as at-plan-gate=1h30m",
		},
	},
	"internal/cli/backlog.go": {
		"names the flag that a person gave": {
			"--body-file %s: %v",
			"--stage %s is not a stage",
			"ygg backlog list: --stage %s is not a stage; the stages are %s\n",
		},
	},
	"internal/cli/cli.go": {
		"names the flag that a person gave": {
			"--interval %s is not between 50ms and 1h",
		},
	},
	"internal/cli/doctor.go": {
		"is a version": {
			"podman %s, rootless, at %s",
		},
		"names the flag that a person gave": {
			"%s holds the graph %s, so --graph %s can't find it",
			": the pack holds no graph, so --graph ",
		},
	},
	"internal/cli/models.go": {
		"tells what a process said": {
			"the model network %s is not internal (podman network inspect says %q): it must have no route out; run scripts/ygg-models.sh start",
		},
	},
	"internal/cli/models_life.go": {
		"names the command that a person gave": {
			"ygg models %s: needs a model name\n%s",
			"ygg models %s: not available here\n",
			"ygg models %s: unexpected argument %q\n%s",
		},
	},
	"internal/cli/models_setup.go": {
		"names the flag that a person gave": {
			"--price %q is not <number>:<number>[:<number>] of plain decimals",
		},
	},
	"internal/cli/run_clean.go": {
		"names the flag that a person gave": {
			"--config %s: %w",
		},
	},
	"internal/cli/runitem.go": {
		"begins a note in the tracker": {
			"ygg run ",
		},
	},
	"internal/cli/runs.go": {
		"names a command with no value in it": {
			"The run index does not hold it: ygg dashboard workspace reindex adds the runs of ",
		},
		"names the flag that a person gave": {
			"--config %s: %s; %s",
			"--older-than %q is no time: give one above nothing, such as 36h or 7d",
			"--older-than %q is not a duration, such as 36h or 7d",
			"--state %q is not a state of the run list: %s",
		},
	},
	"internal/cli/workspace.go": {
		"names the flag that a person gave": {
			"--root %q is not an absolute path",
		},
	},
	"internal/engine/taskretry.go": {
		"is a note in the ledger": {
			"ygg run retry ",
		},
	},
	"internal/fixture/capture.go": {
		"names the flag that a person gave": {
			"--exclude %q: want a path in the run's folder, such as transcripts",
			"--exclude %s names nothing in %s: %w",
			"--exclude %s: a fixture's run holds its run.json and its ledger",
			"--id %q: want lower-case letters, digits and dashes",
			"--include %s holds %s; include a folder beside it",
			"--include %s is in %s, which capture reads already",
			"--include %s=%s: the store holds %s already",
			"--include %s=%s: want a folder of the store, such as scripts",
			"--last-visit %q: want a name of lower-case letters, digits and dashes",
			"--last-visit %s: want a time from the run's start in whole milliseconds",
			"--map %s is given twice",
			"--map %s: it is %s or in it, which capture writes already",
			"--map %s=%s: the fixture holds no %s",
			"--map %s=%s: want a place in the fixture, such as proj, store/realms or .",
			"--map %s=%s: want an absolute folder or file the run names, such as /srv/umbrella/helheim-go",
			"--run %q is not a run id",
			"--since %s: want whole milliseconds",
			"--state %q: want lower-case letters, digits and dashes",
		},
	},
	"internal/fixture/generate.go": {
		"names the flag that a person gave": {
			"--out %s: want a path of letters, digits and . _ + - / only, so it can stand in the run's files as it is",
		},
	},
	"internal/gateway/engine.go": {
		"names the process that failed": {
			"podman %s: %w",
		},
	},
	"internal/graphserve/store.go": {
		"names the flag that a person gave": {
			"%s holds the graph %s, so --graph %s can't find it",
		},
	},
	"internal/graphserve/write.go": {
		"names the process that was started": {
			"could not start ygg run %s: %w",
		},
	},
	"internal/run/process.go": {
		"names the flag that a person gave": {
			"--library %s: factory.yaml has no library %s (its libraries: %s); --library reads one of them from another folder",
			"--library %s=%s: %w",
			"--library applies to a library graph (<library>/<graph>, a library of factory.yaml), and --graph %s is not one",
			"--set %q is not <name>=<value>",
			"--set %s is given twice; give each parameter one value",
			"--set applies to a library graph (<library>/<graph>, a library of factory.yaml), and --graph %s is not one",
		},
	},
	"internal/runcopy/runcopy.go": {
		"names the flag that a person gave": {
			"--from %q names no commit of the project's repository",
		},
	},
	"internal/runview/runviewtest/runviewtest.go": {
		"is a file of a test's fixture": {
			"\nchecks:\n  unit: [sh, -c, \"test -f ",
		},
	},
}

// Every command that Odin prints for a person is made by Line. This reads the texts of the source and finds a value that a
// text puts into a command, or after a flag, itself. It does not find a command that is joined from words that are not in one
// text, one of the pages' scripts, or a placeholder in a text with no value.
func TestEveryPrintedCommandIsALine(t *testing.T) {
	t.Parallel()
	allowed, left := map[[2]string]bool{}, map[[2]string]bool{}
	for file, reasons := range others {
		for _, texts := range reasons {
			for _, text := range texts {
				allowed[[2]string{file, text}], left[[2]string{file, text}] = true, true
			}
		}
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
				if call, ok := n.(*ast.CallExpr); ok {
					if fun, ok := call.Fun.(*ast.SelectorExpr); ok && strings.HasSuffix(fun.Sel.Name, "ln") {
						for i, a := range call.Args[:max(len(call.Args)-1, 0)] {
							if text, ok := ending(a); ok && before.MatchString(text) {
								t.Errorf("%s prints a value after %q itself", set.Position(call.Args[i+1].Pos()), text)
							}
						}
					}
				}
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				text, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Errorf("%s: %v", set.Position(lit.Pos()), err)
				}
				at := [2]string{strings.TrimPrefix(filepath.ToSlash(path), "../../"), text}
				switch {
				case allowed[at]:
					delete(left, at)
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
		t.Errorf("%s holds no string %q any more: take it off the list", o[0], o[1])
	}
}

// ending is the text that e ends in, when it ends in one that the source holds.
func ending(e ast.Expr) (string, bool) {
	if sum, ok := e.(*ast.BinaryExpr); ok {
		e = sum.Y
	}
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	text, err := strconv.Unquote(lit.Value)
	return text, err == nil
}

func TestWhatPutsAValueIntoACommand(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"run: ygg run clean --project ", "ygg models load %s", "ygg run %s %s %s --project %s", "(git -C %s log)", "podman rm -f %s", "rm -r ",
		"sudo %s cdi", " --config %s", "git rm ", "ygg view run --project '%s'", `ygg view run --project "%s"`, "rm -r '%s'", "podman rm %[1]s", "--project %[2]q", "rm %s",
		"rm -r -- %s", "podman rm -f -- %s", "git rm -- '%s'"} {
		if !put.MatchString(s) {
			t.Errorf("%q is not found", s)
		}
	}
	for _, s := range []string{"see ygg run clean --project", "--project", "podman rm -f", "rm -r", "remove it with git rm --"} {
		if !before.MatchString(s) {
			t.Errorf("%q before a value is not found", s)
		}
	}
	for _, s := range []string{"the run %s", "it is at %s", "confirm %s", "'%s' is a name", "ygg has %s"} {
		if put.MatchString(s) || before.MatchString(s) {
			t.Errorf("%q is found", s)
		}
	}
}
