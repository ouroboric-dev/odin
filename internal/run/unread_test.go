package run

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/realm"
)

// withNoGraph makes the realm in dir one that offers no graph, as a build realm is: a pack with its graph at its top has other files there too.
func withNoGraph(t *testing.T, dir string) {
	edit(t, filepath.Join(dir, "pack.yaml"), "graph: graph.yaml\n", "")
}

// The files of a realm that no run reads may differ, and the run says nothing. The proof that none reads them is
// TestARunTakesNothingFromARealmsOwnFiles in internal/engine.
func TestARunSaysNothingOfWhatNoRunReads(t *testing.T) {
	t.Parallel()
	const (
		image = "sandbox: { build: %s }\n"
		leaf  = "leaf:\n  description: x\n  template: templates/api\n  first_commit: [LICENSE]\n  implementer: %s\n  checks: [unit]\n"
	)
	from := func(shape, with string) string { return strings.ReplaceAll(shape, "%s", with) }
	guards := func(f string) string { return "in what guards: " + f + " (" }
	for name, c := range map[string]struct {
		pack string            // what the realm's pack.yaml has more
		has  map[string]string // the realm's files at the start, beside those that every case has
		file string            // what differs
		how  string            // "" other bytes, or gone, new, bit, link
		want string            // the refusal, "" for none
		line string            // what the run says, "" for nothing
	}{
		"its README":                      {file: "README.md"},
		"its README, gone":                {file: "README.md", how: "gone"},
		"a new file at the top":           {file: "notes.txt", how: "new"},
		"a test at the top":               {file: "pack_test.go"},
		"its own lists":                   {file: "guardrails.yaml"},
		"the bit of a file":               {file: "README.md", how: "bit"},
		"its docs":                        {file: "docs/1/spec.md"},
		"its docs, gone":                  {file: "docs/1/spec.md", how: "gone"},
		"its own CI":                      {file: ".github/workflows/ci.yml"},
		"its CI, new":                     {file: ".github/workflows/more.yml", how: "new"},
		"its layer, new":                  {file: ".ygg/guardrails/hierarchy.yaml", how: "new"},
		"more beside its layer":           {file: ".ygg/guardrails/more.yaml", how: "new", want: guards(".ygg/guardrails/more.yaml")},
		"the layer of a template":         {file: "templates/starter/.ygg/guardrails/hierarchy.yaml", how: "new", want: guards("templates/starter/.ygg/guardrails/hierarchy.yaml")},
		"its layer, when it is its image": {pack: from(image, "."), has: map[string]string{"Containerfile": "x\n"}, file: ".ygg/guardrails/hierarchy.yaml", how: "new", want: guards(".ygg/guardrails/hierarchy.yaml")},
		"a layer in another folder":       {file: "more/.ygg/guardrails/hierarchy.yaml", how: "new", want: guards("more/.ygg/guardrails/hierarchy.yaml")},
		"beside an image":                 {pack: from(image, "image"), has: map[string]string{"image/Containerfile": "COPY a /b\n"}, file: "README.md"},

		"a folder that nobody listed":    {file: "more/README.md", how: "new", want: guards("more/README.md")},
		"a folder named as docs is":      {file: "docsmore/a.md", how: "new", want: guards("docsmore/a.md")},
		"docs in another folder":         {file: "more/docs/a.md", how: "new", want: guards("more/docs/a.md")},
		"the dev container of the realm": {file: ".devcontainer/devcontainer.json", how: "new", want: guards(".devcontainer/devcontainer.json")},
		"a folder of an image, unnamed":  {file: "devcontainer/Containerfile", how: "new", want: guards("devcontainer/Containerfile")},
		"a link at the top":              {file: "README.md", how: "link", want: "the realm helheim-go can't be read now, so nobody can tell whether what guards in it changed"},
		"a link in its docs":             {file: "docs/more.md", how: "link", want: "the realm helheim-go can't be read now, so nobody can tell whether what guards in it changed"},

		"a realm that is its own image":         {pack: from(image, "."), has: map[string]string{"Containerfile": "x\n"}, file: "README.md", want: guards("README.md")},
		"its docs, when it is its image":        {pack: from(image, "."), has: map[string]string{"Containerfile": "x\n"}, file: "docs/1/spec.md", want: guards("docs/1/spec.md")},
		"an image in docs":                      {pack: from(image, "docs"), has: map[string]string{"docs/Containerfile": "x\n"}, file: "docs/1/spec.md", want: guards("docs/1/spec.md")},
		"the README beside an image there":      {pack: from(image, "docs"), has: map[string]string{"docs/Containerfile": "x\n"}, file: "README.md"},
		"an image in .github":                   {pack: from(image, ".github"), has: map[string]string{".github/Containerfile": "x\n"}, file: ".github/workflows/ci.yml", want: guards(".github/workflows/ci.yml")},
		"an acceptance image in docs":           {pack: "sandbox: { build: image, acceptance: { build: docs/1 } }\n", has: map[string]string{"image/Containerfile": "x\n", "docs/1/Containerfile": "x\n"}, file: "docs/1/spec.md", want: guards("docs/1/spec.md")},
		"a graph at the top":                    {pack: "graph", file: "README.md", want: guards("README.md")},
		"a prompt in docs":                      {pack: from(leaf, "docs/build.md"), has: map[string]string{"docs/build.md": "x\n"}, file: "docs/build.md", line: "It changed since"},
		"a file beside a prompt in docs":        {pack: from(leaf, "docs/build.md"), has: map[string]string{"docs/build.md": "x\n"}, file: "docs/more.md", how: "new", want: guards("docs/more.md")},
		"a file at the top that is named":       {pack: from(leaf, "prompts/build.md"), has: map[string]string{"prompts/build.md": "x\n"}, file: "LICENSE", how: "new", want: guards("LICENSE")},
		"a start at the top":                    {pack: "product: { start: start.sh }\n", has: map[string]string{"start.sh": "x\n"}, file: "lib.sh", how: "new", want: guards("lib.sh")},
		"a file in a folder that is named":      {pack: strings.Replace(from(leaf, "prompts/build.md"), "description: x", "description: see docs/1", 1), has: map[string]string{"prompts/build.md": "x\n"}, file: "docs/1/spec.md", want: guards("docs/1/spec.md")},
		"a COPY that leads out":                 {pack: from(image, "image"), has: map[string]string{"image/Containerfile": "COPY ../README.md /x\n"}, file: "README.md", want: guards("README.md")},
		"a COPY of all that is there":           {pack: from(image, "image"), has: map[string]string{"image/Containerfile": "COPY [\"..\", \"/x\"]\n"}, file: "docs/1/spec.md", want: guards("docs/1/spec.md")},
		"an include that leads out":             {has: map[string]string{"templates/starter/compose.yaml.tmpl": "include:\n  - ../../docs/1/spec.md\n"}, file: "docs/1/spec.md", want: guards("docs/1/spec.md")},
		"an extends that leads to a folder":     {has: map[string]string{"templates/starter/compose.yaml.tmpl": "extends: { file: '../../docs/1' }\n"}, file: "docs/1/spec.md", want: guards("docs/1/spec.md")},
		"an include that a new one has":         {has: map[string]string{"templates/starter/README.md": "x\n"}, file: "README.md", how: "led", want: guards("README.md, templates/starter/README.md")},
		"a script that leads out of its folder": {pack: from(image, "image"), has: map[string]string{"image/Containerfile": "x\n", "image/s.sh": "cat \"$(dirname \"$0\")/../README.md\"\n"}, file: "README.md", want: guards("README.md")},
		"what git writes files by":              {file: ".gitattributes", how: "new", want: guards(".gitattributes")},
		"an include that stays":                 {has: map[string]string{"templates/starter/a/compose.yaml.tmpl": "include: [../README.md]\n"}, file: "README.md"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := keepingRunOf(t, func(realm string) {
				for _, f := range []string{"README.md", "pack_test.go", "guardrails.yaml", "docs/1/spec.md", ".github/workflows/ci.yml", "templates/api/LICENSE"} {
					putFile(t, realm, f, "x\n")
				}
				for f, text := range c.has {
					putFile(t, realm, f, text)
				}
				if c.pack != "graph" {
					withNoGraph(t, realm)
				}
				pack := filepath.Join(realm, "pack.yaml")
				if err := os.WriteFile(pack, append(mustRead(t, pack), strings.TrimPrefix(c.pack, "graph")...), 0o644); err != nil {
					t.Fatal(err)
				}
			})
			file := filepath.Join(k.realm, c.file)
			var err error
			switch c.how {
			case "gone":
				err = os.Remove(file)
			case "bit":
				err = os.Chmod(file, 0o755)
			case "link":
				if err = os.Remove(file); err == nil || errors.Is(err, fs.ErrNotExist) {
					err = os.Symlink("pack.yaml", file)
				}
			case "led":
				putFile(t, k.realm, "templates/starter/README.md", "see ../../README.md\n")
				putFile(t, k.realm, c.file, "y\n")
			default:
				if _, serr := os.Stat(file); (c.how == "new") != errors.Is(serr, fs.ErrNotExist) {
					t.Fatalf("%s: %v", c.file, serr)
				}
				putFile(t, k.realm, c.file, "y\n")
			}
			if err != nil {
				t.Fatal(err)
			}
			s, err := LoadState(k.dir)
			if err != nil {
				t.Fatal(err)
			}
			status, serr := MovedToRead(ctx, k.dir, Operator{}, s)
			var lines []string
			r, err := k.open(t)
			if err == nil {
				lines = r.Moved
			}
			for what, got := range map[string]struct {
				lines []string
				err   error
			}{"Open()": {lines, err}, "the status": {status, serr}} {
				switch text := strings.Join(got.lines, "\n"); {
				case c.want != "":
					if got.err == nil || !strings.Contains(got.err.Error(), c.want) {
						t.Errorf("%s = %q, %v; want %q", what, text, got.err, c.want)
					}
				case got.err != nil:
					t.Errorf("%s = %v", what, got.err)
				case c.line == "" && text != "" || !strings.Contains(text, c.line):
					t.Errorf("%s says %q, want %q", what, text, c.line)
				}
			}
		})
	}
}

// What is silent alone stays out of the way of what is not.
func TestWhatNoRunReadsBesideSomethingElse(t *testing.T) {
	t.Parallel()
	start := func(t *testing.T) keeper {
		t.Helper()
		k := keepingRunOf(t, func(realm string) { withNoGraph(t, realm) })
		putFile(t, k.realm, "README.md", "y\n")
		return k
	}
	t.Run("another version", func(t *testing.T) {
		t.Parallel()
		k := start(t)
		edit(t, filepath.Join(k.realm, "pack.yaml"), "version: 0.2.0", "version: 0.3.0")
		if r, err := k.open(t); err != nil || len(r.Moved) != 1 || !strings.Contains(r.Moved[0], "It is 0.3.0 now") {
			t.Errorf("Open() = %v", err)
		}
	})
	t.Run("a check", func(t *testing.T) {
		t.Parallel()
		k := start(t)
		edit(t, filepath.Join(k.realm, "pack.yaml"), "-q, done", "-c, done")
		if _, err := k.open(t); err == nil || !strings.Contains(err.Error(), "in what guards: checks.unit (") {
			t.Errorf("Open() = %v", err)
		}
	})
	t.Run("a run that has no copy", func(t *testing.T) {
		t.Parallel()
		k := start(t)
		keepsNothing(t, k.dir)
		if _, err := k.open(t); err == nil || !strings.Contains(err.Error(), "and the run has no copy of it") {
			t.Errorf("Open() = %v", err)
		}
	})
	t.Run("not committed", func(t *testing.T) {
		t.Parallel()
		k := keepingRunOf(t, func(realm string) {
			withNoGraph(t, realm)
			putFile(t, realm, "README.md", "x\n")
			lgit(t, realm, "init", "-q")
			lgit(t, realm, "add", "-A")
			lgit(t, realm, "commit", "-q", "-m", "the realm")
		})
		putFile(t, k.realm, "README.md", "y\n")
		// Nothing that a run reads differs, and a new run refuses the folder all the same.
		if r, err := k.open(t); err != nil || len(r.Moved) != 1 || !strings.HasSuffix(r.Moved[0], " has changes that are not committed; a new run refuses it.") {
			t.Errorf("Open() = %v", err)
		}
	})
}

// What a run reads is told by both sides, and what nobody can tell counts as read.
func TestWhatARunUsesOfAPack(t *testing.T) {
	t.Parallel()
	plain := &schema.Pack{Name: "own"}
	image := func(at string) *schema.Pack { return &schema.Pack{Sandbox: &schema.PackSandbox{Build: at}} }
	for name, c := range map[string]struct {
		was, now taken
		silent   bool
	}{
		"nothing":                     {taken{pack: plain}, taken{pack: plain}, true},
		"an image that was in docs":   {taken{pack: image("docs")}, taken{pack: plain}, false},
		"an image that is in docs":    {taken{pack: plain}, taken{pack: image("./docs/")}, false},
		"an acceptance image of all":  {taken{pack: &schema.Pack{Sandbox: &schema.PackSandbox{Acceptance: &schema.PackStack{Build: "."}}}}, taken{pack: plain}, false},
		"step patterns in docs":       {taken{pack: &schema.Pack{Scenarios: &schema.PackScenarios{Steps: "docs/steps.txt"}}}, taken{pack: plain}, false},
		"a graph that names docs":     {taken{pack: plain, graph: &schema.Graph{Nodes: []schema.Node{{ID: "a", Run: []string{"cat", "docs/a.md"}}}}}, taken{pack: plain}, false},
		"a check in its own folder":   {taken{pack: &schema.Pack{Checks: map[string][]string{"unit": {"go", "vet", "."}}}}, taken{pack: plain}, true},
		"a check that is called docs": {taken{pack: &schema.Pack{Checks: map[string][]string{"docs": {"/opt/check.sh"}}}}, taken{pack: plain}, false},
		"a file that is not there":    {taken{pack: image("image"), files: realm.Files{"image/Containerfile": "x", "docs/a.md": "a"}}, taken{pack: plain}, false},
	} {
		c.was.dir = t.TempDir()
		if c.was.files == nil {
			c.was.files = realm.Files{"docs/a.md": "a"}
		}
		c.now.files = maps.Clone(c.was.files)
		c.now.files["docs/a.md"] = "b"
		if got := len(c.was.differing(c.now)) == 0; got != c.silent {
			t.Errorf("%s: silent = %v", name, got)
		}
	}
}

// A path can start with what only a shell knows, so each part of a word with a .. in it counts from the file's own folder.
func TestWhereAFileLeads(t *testing.T) {
	t.Parallel()
	for text, silent := range map[string]bool{
		`COPY ../docs /x`:                      false,
		`. "$(dirname "$0")/../docs/a.md"`:     false,
		`cat "${HERE}/../docs/a.md"`:           false,
		`cat $HERE/../docs/a.md`:               false,
		`cat $HERE/lib/../../docs/a.md`:        false,
		`cat $HERE/lib/more/../../../docs/`:    false,
		`cat /opt/../docs/a.md`:                false,
		`cat lib/../../docs/a.md`:              false,
		`cd "$HERE/.."`:                        false,
		`cp -r .. /x`:                          false,
		`cat ../more/a.md`:                     true,
		`cat lib/../docs/a.md`:                 false, // from another folder than its own it would be that
		`go test ./... && echo a..b ... docs/`: true,
		`cat %2e%2e/docs/a.md`:                 true, // nothing here reads such a path
	} {
		dir := t.TempDir()
		putFile(t, dir, "image/s.sh", text+"\n")
		pack := &schema.Pack{Sandbox: &schema.PackSandbox{Build: "image"}}
		was := taken{dir: dir, pack: pack, files: realm.Files{"image/s.sh": "x", "docs/a.md": "a"}}
		now := taken{dir: dir, pack: pack, files: realm.Files{"image/s.sh": "x", "docs/a.md": "b"}}
		if got := len(was.differing(now)) == 0; got != silent {
			t.Errorf("%s: silent = %v", text, got)
		}
	}
}

// The hash of a realm in git is of the bytes in the commit. .gitattributes decides which bytes a checkout writes, and an image is built from those.
func TestTheAttributesOfARealmInGit(t *testing.T) {
	t.Parallel()
	k := keepingRunOf(t, func(dir string) {
		withNoGraph(t, dir)
		pack := filepath.Join(dir, "pack.yaml")
		if err := os.WriteFile(pack, append(mustRead(t, pack), "sandbox: { build: image }\n"...), 0o644); err != nil {
			t.Fatal(err)
		}
		putFile(t, dir, "image/Containerfile", "FROM scratch\n")
		putFile(t, dir, "image/s.sh", "echo\n")
		lgit(t, dir, "init", "-q")
		lgit(t, dir, "add", "-A")
		lgit(t, dir, "commit", "-q", "-m", "the realm")
	})
	tag := func() string {
		t.Helper()
		x, err := realm.Load(k.realm)
		if err != nil {
			t.Fatal(err)
		}
		return x.Stack
	}
	was := tag()
	putFile(t, k.realm, ".gitattributes", "image/s.sh text eol=crlf\n")
	lgit(t, k.realm, "add", "-A")
	lgit(t, k.realm, "commit", "-q", "-m", "attributes")
	if err := os.Remove(filepath.Join(k.realm, "image/s.sh")); err != nil {
		t.Fatal(err)
	}
	lgit(t, k.realm, "checkout", "--", "image/s.sh")
	if is := tag(); is == was || lgit(t, k.realm, "status", "--porcelain") != "" {
		t.Fatalf("the image is %s and was %s; git says %q", is, was, lgit(t, k.realm, "status", "--porcelain"))
	}
	if _, err := k.open(t); err == nil || !strings.Contains(err.Error(), "in what guards: .gitattributes (") {
		t.Errorf("Open() = %v", err)
	}
}
