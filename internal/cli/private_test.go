package cli

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// readable makes the project at dir public or private, and its repositories as public says.
func readable(t *testing.T, dir string, project gungnir.Visibility, public bool) {
	t.Helper()
	u, err := schema.LoadUmbrella(dir)
	if err != nil {
		t.Fatal(err)
	}
	u.Visibility = project
	for p, c := range u.Children {
		c.Visibility = gungnir.VisibilityPrivate
		if public {
			c.Visibility = gungnir.VisibilityPublic
		}
		u.Children[p] = c
	}
	if err := u.Save(dir); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "commit", "-q", "-m", "who can read what", "--", schema.UmbrellaFile)
}

const beware = `, which is private. Once it is in a public repository, everybody can read that.` + "\n"

// A report that is committed in a public project says so when it names a private repository.
func TestACommittedReportThatNamesAPrivateRepository(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "mode: key-points\n")
	id, _ := walk(t, dir, config)
	u, err := schema.LoadUmbrella(dir)
	if err != nil {
		t.Fatal(err)
	}
	rel := filepath.Join("docs", "runs", id+".md")
	quiet := "report: " + filepath.Join(run.Dir(dir, id), "report.md") + "\ncommitted: " + rel + "\n"
	leaf := u.Paths()[0]
	for _, c := range []struct {
		name    string
		project gungnir.Visibility
		public  bool
		more    string
	}{
		{"a private leaf", gungnir.VisibilityPublic, false, rel + ` names "` + leaf + `". This repository lists it already.` + "\n"},
		{"a private project", gungnir.VisibilityPrivate, false, ""},
	} {
		readable(t, dir, c.project, c.public)
		// Each commit needs a change of the report.
		s, err := run.LoadStateToRead(run.Dir(dir, id))
		if err != nil {
			t.Fatal(err)
		}
		s.Loops = map[string]*run.LoopRecord{"build": {Escalation: &run.Escalation{Reason: c.name, Detail: "a check of " + leaf + " failed"}}}
		if err := s.Save(run.Dir(dir, id)); err != nil {
			t.Fatal(err)
		}
		code, out, errOut := ygg(t, "run", "report", id, "--commit", "--project", dir)
		if code != ExitDone || !strings.HasPrefix(out, quiet) || out[len(quiet):] != c.more {
			t.Errorf("%s: exit %d:\n%s%s\nwant\n%s%s", c.name, code, out, errOut, quiet, c.more)
		}
		// Without a commit the person takes the file from the run's folder, which is the only way of a run in a copy.
		file := filepath.Join(run.Dir(dir, id), "report.md")
		want := "report: " + file + "\n" + strings.Replace(c.more, rel, file, 1)
		if code, out, errOut := ygg(t, "run", "report", id, "--project", dir); code != ExitDone || out != want {
			t.Errorf("%s, with no commit: exit %d:\n%s%s\nwant\n%s", c.name, code, out, errOut, want)
		}
	}
}

// The report of a run in a copy goes into the project by hand, so ygg run report says it when it writes the file.
//
// serial: sets HOME and YGG_HOME.
func TestTheReportOfARunInACopyThatNamesAPrivateRepository(t *testing.T) {
	work := workFolder(t)
	dir, config := project(t, "script.yaml", "")
	readable(t, dir, gungnir.VisibilityPublic, false)
	if code, out, errOut := ygg(t, "run", "--project", dir, "--config", config, "--graph", toyRealm(t), "--mode", "key-points"); code != ExitStopped {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	place, id := onlyRun(t, work)
	u, err := schema.LoadUmbrella(place.Dir) // the run can make a repository, which the project's own file does not have yet
	if err != nil {
		t.Fatal(err)
	}
	u.Children = map[string]schema.Child{"repos/app": {Kind: schema.ChildLeaf, Owner: "example-studio", Visibility: gungnir.VisibilityPrivate}}
	if err := u.Save(place.Dir); err != nil {
		t.Fatal(err)
	}
	s, err := run.LoadStateToRead(run.Dir(place.Dir, id))
	if err != nil {
		t.Fatal(err)
	}
	s.Loops = map[string]*run.LoopRecord{"build": {Escalation: &run.Escalation{Reason: "checks", Detail: "a check of repos/app failed"}}}
	if err := s.Save(run.Dir(place.Dir, id)); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(run.Dir(place.Dir, id), "report.md")
	want := "report: " + file + "\n" + file + ` names "repos/app". This repository lists it already.` + "\n"
	if code, out, errOut := ygg(t, "run", "report", id, "--project", dir); code != ExitDone || out != want {
		t.Errorf("exit %d:\n%s%s\nwant\n%s", code, out, errOut, want)
	}
}

// The file for the pull requests of a delivery is named below the lines of the repositories when it names a private one and one of these
// is public, after a delivery and after a push.
func TestTheSpecOfADeliveryThatNamesAPrivateRepository(t *testing.T) {
	t.Parallel()
	const id = "20261225-120000-aaaaaa"
	dir, records := t.TempDir(), t.TempDir()
	put(t, filepath.Join(dir, schema.UmbrellaFile), "root: true\nowner: studio\nvisibility: private\nchildren:\n"+
		"  repos/api: {kind: leaf, owner: studio, visibility: private}\n  repos/web: {kind: leaf, owner: studio, visibility: public}\n")
	gitIn(t, dir, "init", "-q")
	place := runcopy.Place{Dir: records, Project: dir, Copy: &runcopy.Copy{}}
	spec := filepath.Join(run.Dir(records, id), "spec.md")
	if err := os.MkdirAll(filepath.Dir(spec), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, spec, "The website calls repos/api.\n")
	done := func(paths ...string) string {
		d := &schema.Delivery{}
		for _, p := range paths {
			d.Repositories = append(d.Repositories, schema.DeliveredRepo{Path: p, State: "delivered", Landed: strings.Repeat("0123456789", 4), Branch: run.Branch(id)})
		}
		var out strings.Builder
		c := newCommand(t.Context(), nil, &out, io.Discard)
		if code := c.reportDone(&run.State{ID: id, Status: run.StatusDone}, place, d, nil); code != ExitDone {
			t.Errorf("exit %d", code)
		}
		return out.String()
	}
	line := spec + ` names "repos/api"` + beware
	if out := done("repos/api", "repos/web"); !strings.HasSuffix(out, "\n"+line) {
		t.Errorf("it says\n%s\nwant the end\n%s", out, line)
	}
	if out := done("repos/api"); strings.Contains(out, "names") {
		t.Errorf("with nothing public delivered it says\n%s", out)
	}
	// In the project itself a name that it lists is no news, and one of a project below is.
	put(t, filepath.Join(dir, schema.UmbrellaFile), "root: true\nowner: studio\nvisibility: public\nchildren:\n"+
		"  repos/api: {kind: leaf, owner: studio, visibility: private}\n  products/shop: {kind: umbrella, owner: studio, visibility: private}\n")
	if err := os.MkdirAll(filepath.Join(dir, "products", "shop"), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(dir, "products", "shop", schema.UmbrellaFile), "owner: studio\nvisibility: private\nchildren:\n  repos/till: {kind: leaf, owner: studio, visibility: private}\n")
	put(t, spec, "The till is products/shop/repos/till, and calls repos/api.\n")
	if out, want := done("."), spec+` names "products/shop/repos/till"`+beware+spec+` names "products/shop", "repos/api". This repository lists them already.`+"\n"; !strings.HasSuffix(out, "\n"+want) {
		t.Errorf("it says\n%s\nwant the end\n%s", out, want)
	}
	put(t, spec, "The website has a page.\n")
	if out := done("repos/web"); strings.Contains(out, "names") {
		t.Errorf("with nothing private named it says\n%s", out)
	}
}

// Names that can't be read matter only where a public repository gets the text.
func TestNamesThatCannotBeReadWithNothingPublic(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	put(t, filepath.Join(dir, schema.UmbrellaFile), "root: true\nowner: studio\nvisibility: private\nchildren:\n"+
		"  repos/api: {kind: leaf, owner: studio, visibility: private}\n  repos/web: {kind: leaf, owner: studio, visibility: public}\n")
	put(t, filepath.Join(dir, ".gitmodules"), "[submodule \"repos/app\n")
	gitIn(t, dir, "init", "-q")
	say := func(at ...string) string {
		var out strings.Builder
		newCommand(t.Context(), nil, &out, io.Discard).beware(dir, dir, "report.md", []byte("It calls repos/api.\n"), at)
		return out.String()
	}
	if out := say(".", "repos/api"); out != "" {
		t.Errorf("with nothing public it says\n%s", out)
	}
	if out := say(".", "repos/web"); !strings.HasPrefix(out, "ygg can't tell whether report.md names a private repository: ") {
		t.Errorf("with a public website it says\n%s", out)
	}
}

// The status has each sentence, and the text that a person pastes elsewhere has their number alone.
func TestTheStatusSaysWhatGoesIntoAPublicRepository(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "mode: key-points\n")
	id, _ := walk(t, dir, config)
	s, err := run.LoadStateToRead(run.Dir(dir, id))
	if err != nil {
		t.Fatal(err)
	}
	if _, out, _ := ygg(t, "view", "status", id, "--project", dir); strings.Contains(out, "private") {
		t.Errorf("a run with nothing to say says\n%s", out)
	}
	s.Private = map[string][]string{"spec-docs": {`"a.md" goes there and names "repos/api".`}, "plan-gate": {"files", "more files"}}
	if err := s.Save(run.Dir(dir, id)); err != nil {
		t.Fatal(err)
	}
	if _, out, _ := ygg(t, "view", "status", id, "--project", dir); !strings.Contains(out, "\nprivate:  plan-gate: files\nprivate:  plan-gate: more files\nprivate:  spec-docs: \"a.md\" goes there and names \"repos/api\".\n") {
		t.Errorf("the status says\n%s", out)
	}
	_, out, errOut := ygg(t, "run", "report", id, "--redact", "--project", dir)
	if !strings.Contains(out, "\nprivate:  3 line(s) on what goes from a private repository to a public one (ygg view status says what)\n") || strings.Contains(out, "more files") {
		t.Errorf("the evidence says\n%s%s", out, errOut)
	}
}
