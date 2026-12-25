package runcopy

import (
	"encoding/json"
	"os"
	"path/filepath"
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
	put(t, filepath.Join(Root(work, half), "root", "file"), "")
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
		"a copy never finished, and none in place": {work: work, project: p, id: half, words: []string{half, p, Root(work, half), File}},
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
