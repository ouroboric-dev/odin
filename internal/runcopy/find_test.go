package runcopy

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// inPlace gives the folder dir the records of run id.
func inPlace(t *testing.T, dir, id string) {
	t.Helper()
	put(t, filepath.Join(dir, ".factory", "runs", id, "run.json"), "{}\n")
}

func TestFindRun(t *testing.T) {
	home(t)
	const (
		both    = "20261225-120000-bbbbbb" // in place in P, and a copy of P
		placed  = "20261225-120000-cccccc" // in place in P alone
		left    = "20261225-120000-dddddd" // a copy that was never finished, and in place in P
		half    = "20261225-120000-eeeeee" // a copy that was never finished
		unknown = "20261225-120000-ffffff"
	)
	work, p, q := t.TempDir(), checkedOut(t), checkedOut(t)
	copies := map[string]string{}
	for _, id := range []string{runID, both} {
		c, _, err := Make(t.Context(), Spec{Work: work, Run: id, Project: p})
		if err != nil {
			t.Fatal(err)
		}
		copies[id] = filepath.Join(Root(work, id), c.Name)
		inPlace(t, copies[id], id)
	}
	for _, id := range []string{both, placed, left} {
		inPlace(t, p, id)
	}
	put(t, filepath.Join(Root(work, left), "root", "file"), "")
	if err := os.MkdirAll(filepath.Join(Root(work, half), "root"), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(Root(work, half), Making), `{"version":1,"run":"`+half+`","project":"/p","name":"root"}`)
	thawed := filepath.Join(t.TempDir(), "thawed")
	if err := os.CopyFS(thawed, os.DirFS(Root(work, runID))); err != nil {
		t.Fatal(err)
	}
	thawedCopy := filepath.Join(thawed, filepath.Base(copies[runID]))
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(p, link); err != nil {
		t.Fatal(err)
	}

	for name, c := range map[string]struct {
		work, project string
		named         bool
		id            string
		dir, of       string // the place: its folder and its project; dir is "" for a refusal
		copied        bool
		words         []string // of the refusal
	}{
		"a copy, from elsewhere":                   {work: work, project: q, id: runID, dir: copies[runID], of: p, copied: true},
		"a copy comes before the nearest project":  {work: work, project: p, id: both, dir: copies[both], of: p, copied: true},
		"in place in the nearest project":          {work: work, project: p, id: placed, dir: p, of: p},
		"a copy never finished is passed over":     {work: work, project: p, id: left, dir: p, of: p},
		"with a project, in place comes first":     {work: work, project: p, named: true, id: both, dir: p, of: p},
		"with a project, a copy of it":             {work: work, project: p, named: true, id: runID, dir: copies[runID], of: p, copied: true},
		"with a link to the project":               {work: work, project: link, named: true, id: runID, dir: copies[runID], of: p, copied: true},
		"with the folder of the copy as project":   {work: work, project: copies[both], named: true, id: both, dir: copies[both], of: p, copied: true},
		"with another project":                     {work: work, project: q, named: true, id: runID, words: []string{runID, p, q}},
		"with no work folder, in place":            {project: p, id: both, dir: p, of: p},
		"with no work folder, in no place":         {project: p, id: runID, words: []string{"no run " + runID + " in " + p}},
		"a copy outside the work folder":           {work: work, project: thawedCopy, named: true, id: runID, dir: thawedCopy, of: thawedCopy},
		"an unknown run":                           {work: work, project: p, id: unknown, words: []string{unknown, p, filepath.Join(work, "runs")}},
		"an unknown run of a project":              {work: work, project: p, named: true, id: unknown, words: []string{unknown, p, filepath.Join(work, "runs")}},
		"a copy never finished, and none in place": {work: work, project: p, id: half, words: []string{half, p, Root(work, half), "try again later"}},
		"a path for an id":                         {work: work, project: p, id: "../" + runID, words: []string{"is not a run id"}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := FindRun(c.work, c.project, c.named, c.id)
			if c.dir == "" {
				refused(t, err, c.words...)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Dir != c.dir || got.Project != c.of || got.InCopy() != c.copied {
				t.Errorf("found %s of %s, in a copy: %v; want %s of %s, %v", got.Dir, got.Project, got.InCopy(), c.dir, c.of, c.copied)
			}
			if c.copied && (got.Copy == nil || got.Copy.Run != c.id) {
				t.Errorf("the place holds the note %+v", got.Copy)
			}
		})
	}
}

// A copy.json that cannot be trusted is a refusal that names it, never a reason to look elsewhere; only a run in place in the
// project that a person names comes before it is read.
func TestFindRunRefusesABadNote(t *testing.T) {
	t.Parallel()
	p := t.TempDir()
	inPlace(t, p, runID)
	good := Copy{Version: 1, Run: runID, Project: p, Name: "root"}
	for name, c := range map[string]struct {
		change func(*Copy)
		word   string
	}{
		"text that is no JSON":  {nil, "copy.json"},
		"a later version":       {func(c *Copy) { c.Version = 2 }, "version 2"},
		"another run":           {func(c *Copy) { c.Run = "20261225-120000-bbbbbb" }, "20261225-120000-bbbbbb"},
		"a name that leads out": {func(c *Copy) { c.Name = "../../other" }, "../../other"},
		"a name of two parts":   {func(c *Copy) { c.Name = "a/b" }, "a/b"},
		"the folder above":      {func(c *Copy) { c.Name = ".." }, `"..`},
		"the folder itself":     {func(c *Copy) { c.Name = "." }, `"."`},
		"a git folder":          {func(c *Copy) { c.Name = ".git" }, ".git"},
		"a git folder, in caps": {func(c *Copy) { c.Name = ".GIT" }, ".GIT"},
		"no name":               {func(c *Copy) { c.Name = "" }, "empty"},
		"a name like a flag":    {func(c *Copy) { c.Name = "-rf" }, "-rf"},
		"no project":            {func(c *Copy) { c.Project = "" }, "project"},
		"a relative project":    {func(c *Copy) { c.Project = "here" }, "project"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			work, body := t.TempDir(), []byte("{")
			if c.change != nil {
				note := good
				c.change(&note)
				var err error
				if body, err = json.Marshal(note); err != nil {
					t.Fatal(err)
				}
			}
			file := filepath.Join(Root(work, runID), File)
			put(t, file, string(body))
			_, err := FindRun(work, p, false, runID)
			refused(t, err, file, c.word)
			if got, err := FindRun(work, p, true, runID); err != nil || got.Dir != p || got.InCopy() {
				t.Errorf("the run in place in the named project: %+v, %v", got, err)
			}
		})
	}
}

// serial: t.Chdir changes the process's folder.
func TestFindRunNamesTheProjectInFull(t *testing.T) {
	p := t.TempDir()
	inPlace(t, p, runID)
	t.Chdir(filepath.Dir(p))
	if got, err := FindRun("", filepath.Base(p), true, runID); err != nil || got.Dir != p || got.Project != p {
		t.Errorf("a relative project: %+v, %v; want %s", got, err, p)
	}
	t.Chdir(p)
	if got, err := FindRun("", ".", false, runID); err != nil || got.Dir != p || got.Project != p {
		t.Errorf("the current folder: %+v, %v; want %s", got, err, p)
	}
}

func TestWhatStandsInPlaceOfARun(t *testing.T) {
	t.Parallel()
	link, file, noFolder := t.TempDir(), t.TempDir(), t.TempDir()
	put(t, filepath.Join(link, ".factory", "runs", "x"), "")
	if err := os.Symlink("nothing", filepath.Join(link, ".factory", "runs", runID)); err != nil {
		t.Fatal(err)
	}
	if got, err := FindRun(t.TempDir(), link, true, runID); err != nil || got.Dir != link {
		t.Errorf("a link as the run's folder: %+v, %v; want it found, for its reader to refuse", got, err)
	}
	put(t, filepath.Join(file, ".factory", "runs", runID), "")
	put(t, filepath.Join(noFolder, ".factory"), "")
	for name, project := range map[string]string{"a file as the run's folder": file, "a file as .factory": noFolder} {
		if _, err := FindRun(t.TempDir(), project, true, runID); !errors.Is(err, ErrNoRun) {
			t.Errorf("%s: %v; want no run", name, err)
		}
	}
	// A file where the copies are is no reason to say that there is none.
	work := t.TempDir()
	put(t, filepath.Join(work, "runs"), "")
	if _, err := FindRun(work, file, false, runID); err == nil || errors.Is(err, ErrNoRun) || !strings.Contains(err.Error(), filepath.Join(work, "runs")) {
		t.Errorf("a file as the folder of the copies: %v", err)
	}
}

// With no project named, each project above the folder is looked into, and none is chosen when two hold the run.
func TestFindRunChoosesNoneOfTwo(t *testing.T) {
	t.Parallel()
	work, p := t.TempDir(), t.TempDir()
	leaf := filepath.Join(p, "leaf\n--project")
	deep := filepath.Join(leaf, "deep")
	for _, dir := range []string{p, leaf} {
		put(t, filepath.Join(dir, "umbrella.yaml"), "")
	}
	put(t, filepath.Join(deep, "file"), "")
	inPlace(t, p, runID)
	if got, err := FindRun(work, deep, false, runID); err != nil || got.Dir != p {
		t.Errorf("held by the project above the nearest alone: %+v, %v; want %s", got, err, p)
	}
	inPlace(t, leaf, runID)
	_, err := FindRun(work, deep, false, runID)
	var unsure *UnsureError
	if !errors.As(err, &unsure) || !slices.Equal(unsure.Dirs, []string{leaf, p}) || errors.Is(err, ErrNoRun) {
		t.Fatalf("held by two: %v", err)
	}
	if strings.Contains(err.Error(), "\n") {
		t.Errorf("the folder's name wrote a line of its own: %q", err)
	}
	if got, err := FindRun(work, p, false, runID); err != nil || got.Dir != p {
		t.Errorf("from the project above both: %+v, %v", got, err)
	}
	// A copy comes before both.
	if err := os.Mkdir(noted(t, work, p, runID), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := FindRun(work, deep, false, runID); err != nil || !got.InCopy() {
		t.Errorf("with a copy: %+v, %v", got, err)
	}
}

// noted writes the copy.json of a copy of project for run id by hand, with no repository, and returns the project's copy.
func noted(t *testing.T, work, project, id string) string {
	t.Helper()
	b, err := json.Marshal(Copy{Version: 1, Run: id, Project: project, Name: "studio"})
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(Root(work, id), File), string(b))
	return filepath.Join(Root(work, id), "studio")
}
