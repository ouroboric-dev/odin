package run

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// keeper is a run that waits, with a plain graph, a realm and a private skill, whose sources a test then changes.
type keeper struct {
	project, id, dir string
	graph, realm     string // the sources
	skill            string // the source's SKILL.md
	start            string // the commit of the project that the run began from
}

const houseStyle = "---\nname: house-style\ndescription: How we write.\n---\nUse short words.\n"

func keepingRun(t *testing.T) keeper { return keepingRunOf(t, func(string) {}) }

// keepingRunOf is keepingRun with the realm's folder made ready before the start.
func keepingRunOf(t *testing.T, ready func(realm string)) keeper {
	t.Helper()
	store, _ := realmStore(t, map[string]string{"helheim-go": "0.2.0"})
	private := t.TempDir()
	k := keeper{graph: realmWithSkills(t, "house-style"), realm: filepath.Join(store, "helheim-go"), skill: filepath.Join(private, "house-style", "SKILL.md")}
	putFile(t, private, "house-style/SKILL.md", houseStyle)
	putFile(t, k.realm, "run.sh", "echo\n")
	if err := os.Chmod(filepath.Join(k.realm, "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	ready(k.realm)
	cfg := writeConfig(t, t.TempDir(), scriptedRoles+fullCaps+"realms:\n  dir: "+store+"\nskills:\n  private_dir: "+private+"\n")
	k.project = treetest.Build(t, treetest.Node{Owner: "ouroboric-dev", Visibility: "private", Children: map[string]treetest.Node{
		"repos/api": {Owner: "ouroboric-dev", Visibility: "private", Leaf: true, Pin: treetest.Pin{Realm: "helheim-go", Version: "0.2.0"}},
		"repos/app": {Owner: "ouroboric-dev", Visibility: "private", Leaf: true}}})
	k.start = lgit(t, k.project, "rev-parse", "HEAD")
	r, err := Start(ctx, Options{Project: k.project, Config: cfg, Graph: k.graph})
	if err != nil {
		t.Fatalf("Start() = %v", err)
	}
	k.id, k.dir = r.State.ID, r.Dir
	r.Close()
	return k
}

// keepsNothing makes the run in dir one of a ygg that kept no copies.
func keepsNothing(t *testing.T, dir string) {
	t.Helper()
	s, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.KeptSkillsSHA256 = ""
	if err := errors.Join(s.Save(dir), os.RemoveAll(filepath.Join(dir, "kept"))); err != nil {
		t.Fatal(err)
	}
}

func (k keeper) open(t *testing.T, opts ...OpenOption) (*Run, error) {
	t.Helper()
	r, err := Open(ctx, k.project, k.id, "", opts...)
	if err == nil {
		t.Cleanup(func() { r.Close() })
	}
	return r, err
}

// edit puts now in the place of was in a file.
func edit(t *testing.T, file, was, now string) {
	t.Helper()
	text := string(mustRead(t, file))
	if !strings.Contains(text, was) {
		t.Fatalf("%s has no %q", file, was)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(strings.Replace(text, was, now, 1)), info.Mode()); err != nil {
		t.Fatal(err)
	}
}

// A run reads its own copies from its first session on, so nothing that moves on meanwhile reaches it, and it says what a new run takes.
func TestARunGoesOnWithWhatItKept(t *testing.T) {
	t.Parallel()
	k := keepingRun(t)
	r, err := k.open(t)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Moved) != 0 {
		t.Errorf("nothing changed, and the run says %q", r.Moved)
	}
	prompt, err := r.ReadPrompt("", "prompts/build.md")
	if err != nil {
		t.Fatal(err)
	}
	r.Close()

	edit(t, filepath.Join(k.realm, "pack.yaml"), "version: 0.2.0", "version: 0.3.0")
	edit(t, k.skill, "short", "long")
	putFile(t, k.graph, "prompts/build.md", "Another prompt.\n")
	r, err = k.open(t)
	if err != nil {
		t.Fatalf("Open() after its sources moved on = %v", err)
	}
	rl := r.Setup.Realms.Realms["helheim-go"]
	if rl.Version != "0.2.0" || rl.Dir != filepath.Join(k.dir, "kept", "realms", "helheim-go") || r.Setup.GraphPack.Dir != filepath.Join(k.dir, "kept", "graph") {
		t.Errorf("the run reads the realm %s from %s, and the graph from %s", rl.Version, rl.Dir, r.Setup.GraphPack.Dir)
	}
	if got, err := r.ReadPrompt("", "prompts/build.md"); err != nil || string(got) != string(prompt) {
		t.Errorf("ReadPrompt() = %q, %v; want the prompt of the start", got, err)
	}
	if text, err := r.LoadSkills([]string{"house-style"}); err != nil || !strings.Contains(text, "Use short words.") {
		t.Errorf("LoadSkills() = %q, %v; want the skill of the start", text, err)
	}
	want := []string{
		"Run " + k.id + " goes on with the graph toy 0.3.0, with which it began. It changed since, and a new run takes that.",
		"Run " + k.id + " goes on with the realm helheim-go 0.2.0, with which it began. It is 0.3.0 now, and a new run takes that.",
		"Run " + k.id + " goes on with the skill house-style, with which it began. It changed since, and a new run takes that.",
	}
	if strings.Join(r.Moved, "\n") != strings.Join(want, "\n") {
		t.Errorf("Moved = %s\nwant %s", strings.Join(r.Moved, "\n"), strings.Join(want, "\n"))
	}
	if rec := r.State.Realms["helheim-go"]; rec.Dir != k.realm || r.State.GraphDir != k.graph {
		t.Errorf("run.json names %s and %s; want the sources, which a later look compares", rec.Dir, r.State.GraphDir)
	}
	if st, err := os.Stat(filepath.Join(rl.Dir, "run.sh")); err != nil || st.Mode().Perm() != 0o755 {
		t.Errorf("the script of the copy: %v, %v", st, err)
	}
	if err := os.RemoveAll(filepath.Dir(k.skill)); err != nil {
		t.Fatal(err)
	}
	r.Close()
	if r, err = k.open(t); err != nil || !strings.Contains(strings.Join(r.Moved, "\n"), "skill house-style, with which it began. A new run does not find it now.") {
		t.Errorf("after the skill went: %v", err)
	}
}

// The text of more skills is the same as the library gives.
func TestTheKeptSkillsReadAsTheLibraryGivesThem(t *testing.T) {
	t.Parallel()
	private := t.TempDir()
	putFile(t, private, "house-style/SKILL.md", houseStyle)
	putFile(t, private, "no-jargon/SKILL.md", "---\nname: no-jargon\ndescription: Words.\n---\n\n### A heading\n\nPlain words.\n")
	cfg := &schema.Factory{}
	cfg.Skills.PrivateDir = private
	libs, err := openLibraries(cfg)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"no-jargon", "house-style"}
	want, err := libs.Load(names)
	if err != nil {
		t.Fatal(err)
	}
	texts, err := skillTexts(libs, names)
	if err != nil || joinSkills(texts) != want {
		t.Errorf("joinSkills() = %q, %v\nwant %q", joinSkills(texts), err, want)
	}
}

// What guards is never kept old: a source that differs in that stops the run, as it did before a run kept anything, and so does one
// that nobody can read. Fewer hosts are the one difference that is no doubt.
func TestWhatGuardsIsNeverKeptOld(t *testing.T) {
	t.Parallel()
	sandboxed := func(egress string) string {
		return "sandbox:\n  stack: docker.io/library/golang:1.26.7-bookworm@sha256:e8c859f5632dcfde7b32d2012b4351728f6437930887c2f6a91ea242459e5514\n  egress: [" + egress + "]\n"
	}
	pack := func(add string) func(t *testing.T, k keeper) {
		return func(t *testing.T, k keeper) {
			file := filepath.Join(k.realm, "pack.yaml")
			if err := os.WriteFile(file, append(mustRead(t, file), add...), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	template := func(file string) func(t *testing.T, k keeper) {
		return func(t *testing.T, k keeper) { putFile(t, k.realm, "templates/app/"+file, "x\n") }
	}
	const made = "in what guards: "
	for name, c := range map[string]struct {
		change func(t *testing.T, k keeper)
		want   string // "" goes on
	}{
		"a check of the realm":     {func(t *testing.T, k keeper) { edit(t, filepath.Join(k.realm, "pack.yaml"), "-q, done", "-c, done") }, "the realm helheim-go changed since the run started, in what guards: checks.unit ("},
		"the image of the sandbox": {pack(sandboxed("")), "in what guards: sandbox.stack (was none, is docker.io/library/golang:1.26.7-bookworm@sha256:"},
		"a stage of the graph": {func(t *testing.T, k keeper) {
			edit(t, filepath.Join(k.graph, "graph.yaml"), "[test, -s, plan.md]", "[test, -f, plan.md]")
		}, "the graph toy changed since the run started, in what guards: the stage dor: run ("},
		"a comment in the graph": {func(t *testing.T, k keeper) {
			edit(t, filepath.Join(k.graph, "graph.yaml"), "name: toy\n", "name: toy # x\n")
		}, ""},
		"a file that nobody thought of": {func(t *testing.T, k keeper) { putFile(t, k.realm, "more/notes.txt", "x\n") }, "in what guards: more/notes.txt ("},
		"what init writes at the start": {func(t *testing.T, k keeper) { putFile(t, k.realm, "templates/starter/Makefile.tmpl", "x\n") }, "in what guards: templates/starter/Makefile.tmpl ("},
		"its prose":                     {func(t *testing.T, k keeper) { putFile(t, k.realm, "templates/starter/README.md", "x\n") }, made + "templates/starter/README.md ("},
		"the CI of a new repository": {func(t *testing.T, k keeper) {
			putFile(t, k.realm, "templates/app/.github/workflows/ci.yml", "on: push\n")
		}, "in what guards: templates/app/.github/workflows/ci.yml ("},
		"the lists of a new repository": {template("guardrails.yaml"), made + "templates/app/guardrails.yaml ("},
		"its CODEOWNERS":                {template("docs/CODEOWNERS"), made + "templates/app/docs/CODEOWNERS ("},
		"its factory.yaml":              {template("tools/factory.yaml"), made + "templates/app/tools/factory.yaml ("},
		"a list that is prose":          {template(schema.GuardrailsFolder + "/more.md"), made + "templates/app/" + schema.GuardrailsFolder + "/more.md ("},
		"its CI in prose":               {template(".github/more.md"), made + "templates/app/.github/more.md ("},
		"its linter":                    {template(".golangci.yml"), made + "templates/app/.golangci.yml ("},
		"what its secret scan allows":   {template(".gitleaks.toml"), made + "templates/app/.gitleaks.toml ("},
		"its devcontainer":              {template(".devcontainer/devcontainer.json"), made + "templates/app/.devcontainer/devcontainer.json ("},
		"a script of it":                {template("scripts/check.sh"), made + "templates/app/scripts/check.sh ("},
		"the bit of a file of the template": {func(t *testing.T, k keeper) {
			if err := os.Chmod(filepath.Join(k.realm, "templates/app/README.md"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(filepath.Join(k.realm, "templates/app/Makefile"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, made + "templates/app/Makefile, templates/app/README.md ("},
		"another part of pack.yaml": {func(t *testing.T, k keeper) {
			edit(t, filepath.Join(k.realm, "pack.yaml"), "the toy app", "another app")
		}, "in what guards: leaves.repos/app.description (was the toy app, is another app) ("},
		"a source that is gone":   {func(t *testing.T, k keeper) { os.RemoveAll(k.realm) }, "the realm helheim-go can't be read now, so nobody can tell whether what guards in it changed"},
		"the prose of a template": {template("docs/more.md"), made + "templates/app/docs/more.md ("},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := keepingRunOf(t, func(realm string) {
				putFile(t, realm, "templates/app/README.md", "x\n")
				putFile(t, realm, "templates/app/Makefile", "x\n")
			})
			before := mustRead(t, filepath.Join(k.dir, "run.json"))
			c.change(t, k)
			_, err := k.open(t)
			if c.want == "" {
				if err != nil {
					t.Errorf("Open() = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "Put it back") || !strings.Contains(err.Error(), "or start a new run") {
				t.Errorf("Open() = %v, want a refusal that says %q", err, c.want)
			}
			if string(mustRead(t, filepath.Join(k.dir, "run.json"))) != string(before) {
				t.Error("the refusal wrote run.json")
			}
			// The status says the same while the run waits.
			s, lerr := LoadState(k.dir)
			if lerr != nil {
				t.Fatal(lerr)
			}
			if _, merr := MovedToRead(ctx, k.dir, Operator{}, s); merr == nil || err != nil && merr.Error() != err.Error() {
				t.Errorf("MovedToRead() = %v, want %v", merr, err)
			}
		})
	}
}

// The refusal has the way out: the command that puts the realm back to what the run began with, for a git repository, and for a
// folder without one. After it the run goes on. A run that knows no commit of its git realm has no command to give.
func TestARealmIsPutBackWithThePrintedCommand(t *testing.T) {
	t.Parallel()
	in := func(t *testing.T, dir string, args ...string) {
		t.Helper()
		if _, err := git.Run(ctx, dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct{ git, forget bool }{"a git repository": {git: true}, "a folder": {}, "no commit is known": {true, true}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := keepingRunOf(t, func(source string) {
				if c.git {
					in(t, source, "init", "-q", "-b", "main")
					in(t, source, "add", "-A")
					in(t, source, "commit", "-q", "-m", "the realm")
				}
			})
			edit(t, filepath.Join(k.realm, "pack.yaml"), "-q, done", "-c, done")
			if c.git {
				in(t, k.realm, "commit", "-q", "-a", "-m", "another check")
			}
			if c.forget {
				s, err := LoadState(k.dir)
				if err != nil {
					t.Fatal(err)
				}
				rec := s.Realms["helheim-go"]
				rec.Commit = ""
				s.Realms["helheim-go"] = rec
				if err := s.Save(k.dir); err != nil {
					t.Fatal(err)
				}
			}
			_, err := k.open(t)
			if err == nil {
				t.Fatal("the run goes on with an older check")
			}
			if c.forget {
				if !strings.HasSuffix(err.Error(), "Put it back as it was until the run is done. Then answer the stop again; or start a new run") {
					t.Errorf("Open() = %v", err)
				}
				return
			}
			_, rest, _ := strings.Cut(err.Error(), "Put it back until the run is done: ")
			command, _, ok := strings.Cut(rest, ". Then answer the stop again; or start a new run")
			if !ok {
				t.Fatalf("Open() = %v, want the command that puts it back", err)
			}
			if out, err := exec.Command("sh", "-c", command).CombinedOutput(); err != nil {
				t.Fatalf("%s: %v\n%s", command, err, out)
			}
			r, err := k.open(t)
			if err != nil {
				t.Fatalf("Open() after %s = %v", command, err)
			}
			if len(r.Moved) != 0 {
				t.Errorf("the run says that something moved on: %q", r.Moved)
			}
		})
	}
}

// Every copy is checked by the hash in run.json before anything of it is read, whatever its source says.
func TestAChangedCopyIsRefused(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(kept string) error{
		"a file of the realm": func(kept string) error {
			return os.WriteFile(filepath.Join(kept, "realms/helheim-go/pack.yaml"), []byte("name: ["), 0o644)
		},
		"a prompt of the graph": func(kept string) error {
			return os.WriteFile(filepath.Join(kept, "graph/prompts/build.md"), []byte("x"), 0o644)
		},
		"the skills":            func(kept string) error { return os.WriteFile(filepath.Join(kept, "skills.json"), []byte("[]"), 0o644) },
		"a link for the skills": func(kept string) error { return relink(filepath.Join(kept, "skills.json")) },
		"a link in a realm": func(kept string) error {
			return os.Symlink("/etc/hostname", filepath.Join(kept, "realms/helheim-go/more"))
		},
		"a link for a realm":    func(kept string) error { return relink(filepath.Join(kept, "realms/helheim-go")) },
		"a link for the folder": relink,
		"an extra file": func(kept string) error {
			return os.WriteFile(filepath.Join(kept, "realms/helheim-go/more"), nil, 0o644)
		},
		"an extra file on top":      func(kept string) error { return os.WriteFile(filepath.Join(kept, "more"), nil, 0o644) },
		"an extra realm":            func(kept string) error { return os.Mkdir(filepath.Join(kept, "realms/more"), 0o755) },
		"a .git, which no hash has": func(kept string) error { return os.Mkdir(filepath.Join(kept, "realms/helheim-go/.git"), 0o755) },
		"the bit of a script":       func(kept string) error { return os.Chmod(filepath.Join(kept, "realms/helheim-go/run.sh"), 0o644) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := keepingRun(t)
			if err := change(filepath.Join(k.dir, "kept")); err != nil {
				t.Fatal(err)
			}
			if _, err := k.open(t); err == nil || !strings.Contains(err.Error(), "that the run kept") && !strings.Contains(err.Error(), "what the run kept") || !strings.Contains(err.Error(), "/kept") || !strings.Contains(err.Error(), "start a new run") {
				t.Errorf("Open() = %v, want a refusal of the copy", err)
			}
		})
	}
}

// relink moves path away and puts a link to it in its place.
func relink(path string) error {
	if err := os.Rename(path, path+"-moved"); err != nil {
		return err
	}
	if strings.HasSuffix(filepath.Dir(path), "kept") || strings.HasSuffix(filepath.Dir(path), "realms") { // out of the folder, or its name is what is refused
		to := filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(path))), "moved")
		if err := os.Rename(path+"-moved", to); err != nil {
			return err
		}
		return os.Symlink(to, path)
	}
	return os.Symlink(path+"-moved", path)
}

// A run of an older ygg has no copies, and one that was killed may lack some. It gets them when it goes on, as long as every source is
// as recorded; else it is refused as before, and keeps nothing.
func TestARunFromBeforeKeepsWhenAllMatches(t *testing.T) {
	t.Parallel()
	before := func(t *testing.T) keeper {
		t.Helper()
		k := keepingRun(t)
		keepsNothing(t, k.dir)
		putFile(t, k.dir, "kept.part/half", "x") // what a kill left
		return k
	}
	t.Run("all matches", func(t *testing.T) {
		t.Parallel()
		k := before(t)
		r, err := k.open(t)
		if err != nil {
			t.Fatal(err)
		}
		r.Close()
		if _, err := os.Lstat(filepath.Join(k.dir, "kept.part")); err == nil {
			t.Error("the half copy is still there")
		}
		edit(t, filepath.Join(k.realm, "pack.yaml"), "version: 0.2.0", "version: 0.3.0")
		edit(t, k.skill, "short", "long")
		if r, err = k.open(t); err != nil || len(r.Moved) != 2 {
			t.Errorf("Open() after the sources moved = %v", err)
		}
	})
	for name, change := range map[string]func(t *testing.T, k keeper){
		"the realm changed": func(t *testing.T, k keeper) { putFile(t, k.realm, "prompts/more.md", "x\n") },
		"the graph changed": func(t *testing.T, k keeper) { putFile(t, k.graph, "prompts/build.md", "x\n") },
		"a skill changed":   func(t *testing.T, k keeper) { edit(t, k.skill, "short", "long") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := before(t)
			change(t, k)
			if _, err := k.open(t); err == nil || !strings.Contains(err.Error(), "changed since the run started") || !strings.Contains(err.Error(), "Put ") || !strings.Contains(err.Error(), "or start a new run") {
				t.Errorf("Open() = %v, want the refusal of before, with what to put back", err)
			}
			if _, err := os.Lstat(filepath.Join(k.dir, "kept")); err == nil {
				t.Error("the refused run keeps something")
			}
		})
	}
	t.Run("one copy is missing", func(t *testing.T) {
		t.Parallel()
		k := keepingRun(t)
		realmCopy := filepath.Join(k.dir, "kept", "realms", "helheim-go")
		if err := os.RemoveAll(realmCopy); err != nil {
			t.Fatal(err)
		}
		if _, err := k.open(t); err != nil {
			t.Fatal(err)
		}
		if got, err := realm.HashPlain(realmCopy); err != nil || len(got) != 64 {
			t.Errorf("the copy was not made again: %v", err)
		}
	})
	t.Run("a command that only reads keeps nothing", func(t *testing.T) {
		t.Parallel()
		k := before(t)
		r, err := OpenForExport(ctx, k.project, k.id, Hooks{})
		if err != nil {
			t.Fatal(err)
		}
		r.Close()
		if _, err := os.Lstat(filepath.Join(k.dir, "kept")); err == nil {
			t.Error("an export made the copies")
		}
	})
}

// A source that changes between the check of its hash and the copy gives no copy.
func TestASourceThatChangesWhileItIsCopied(t *testing.T) {
	t.Parallel()
	k := keepingRun(t)
	r, err := k.open(t)
	if err != nil {
		t.Fatal(err)
	}
	keepsNothing(t, k.dir)
	r.Setup.GraphPack.Dir = k.graph
	putFile(t, k.graph, "late.md", "x\n")
	if err := r.keep(); err == nil || !strings.Contains(err.Error(), k.graph+" changed while the run made its copy of it; run the command again") {
		t.Errorf("keep() = %v", err)
	}
	for _, name := range []string{"kept/graph", "kept.part"} {
		if _, err := os.Lstat(filepath.Join(k.dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s is there: %v", name, err)
		}
	}
}

// A realm that joins the run later is kept when it joins.
func TestARealmThatJoinsIsKept(t *testing.T) {
	t.Parallel()
	store, cfg := realmStore(t, map[string]string{"midgard-react": "0.1.0", "helheim-go": "0.2.0"})
	source := filepath.Join(store, "helheim-go")
	lgit(t, source, "init", "-q")
	lgit(t, source, "add", "-A")
	lgit(t, source, "commit", "-q", "-m", "the realm")
	r, err := Start(ctx, Options{Project: treetest.Build(t, pinned("midgard-react", "0.1.0", nil)), Config: cfg, Graph: "midgard-react"})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.AddRealms([]schema.Pin{{Realm: "helheim-go", Version: "0.2.0", Where: "repos/api"}}); err != nil {
		t.Fatal(err)
	}
	if got := r.Setup.Realms.Realms["helheim-go"].Dir; got != filepath.Join(r.Dir, "kept", "realms", "helheim-go") {
		t.Errorf("the run reads the realm from %s", got)
	}
	// The graph pack, which is a realm too, is kept once.
	if entries, err := os.ReadDir(filepath.Join(r.Dir, "kept", "realms")); err != nil || len(entries) != 1 {
		t.Errorf("kept/realms has %v, %v", entries, err)
	}
	s, err := LoadState(r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if rec := s.Realms["helheim-go"]; rec.Dir != source || rec.Commit != lgit(t, source, "rev-parse", "HEAD") {
		t.Errorf("run.json names %s at %q", rec.Dir, rec.Commit)
	}
}

// The copies are as readable as the run's folder, no more and no less for a script.
func TestTheCopiesHaveTheModeOfTheRunsFolder(t *testing.T) {
	t.Parallel()
	k := keepingRun(t)
	top, err := os.Stat(k.dir)
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(filepath.Join(k.dir, "kept"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() && info.Mode().Perm() != top.Mode().Perm() || !d.IsDir() && info.Mode().Perm()&0o022 != 0 {
			t.Errorf("%s has the mode %v", p, info.Mode())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
