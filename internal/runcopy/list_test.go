package runcopy

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRunsOfAProject(t *testing.T) {
	t.Parallel()
	const (
		first  = "20261225-100000-aaaaaa" // a copy of P
		second = "20261225-110000-bbbbbb" // in place in P
		third  = "20261225-120000-cccccc" // a copy of P, by a link to it
		other  = "20261225-130000-dddddd" // a copy of Q
		broken = "20261225-140000-eeeeee" // a copy.json that does not parse
		bare   = "20261225-150000-ffffff" // a copy with no records
		half   = "20261225-160000-000000" // no copy.json
		linked = "20261225-170000-111111" // a link to a copy of P
	)
	work, p, q := t.TempDir(), t.TempDir(), t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(p, link); err != nil {
		t.Fatal(err)
	}
	inPlace(t, p, second)
	put(t, filepath.Join(p, ".factory", "runs", "notes.txt"), "")
	for id, of := range map[string]string{first: p, third: link, other: q} {
		inPlace(t, noted(t, work, of, id), id)
	}
	noted(t, work, p, bare)
	put(t, filepath.Join(Root(work, broken), File), "{")
	put(t, filepath.Join(Root(work, half), "studio", "file"), "")
	put(t, filepath.Join(work, "runs", "not-a-run", File), "{")
	away := t.TempDir()
	inPlace(t, noted(t, away, p, linked), linked)
	if err := os.Symlink(Root(away, linked), Root(work, linked)); err != nil {
		t.Fatal(err)
	}

	list := func(work, project string) (got []string, unread []Unread) {
		t.Helper()
		runs, unread, err := RunsOf(work, project)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range runs {
			line := r.ID + " in place"
			if r.InCopy() {
				line = r.ID + " in a copy"
			}
			if _, err := os.Stat(filepath.Join(r.Records(), "run.json")); err != nil {
				t.Errorf("%s: %v", r.ID, err)
			}
			got = append(got, line)
		}
		return got, unread
	}
	want := []string{first + " in a copy", second + " in place", third + " in a copy"}
	for _, project := range []string{p, link} {
		got, unread := list(work, project)
		if !slices.Equal(got, want) {
			t.Errorf("the runs of %s are %q, want %q", project, got, want)
		}
		if len(unread) != 2 || unread[0].ID != broken || unread[1].ID != linked {
			t.Fatalf("not read: %v, want %s and %s", unread, broken, linked)
		}
		for i, word := range []string{filepath.Join(Root(work, broken), File), Root(work, linked)} {
			if !strings.Contains(unread[i].Err.Error(), word) {
				t.Errorf("%v does not name %s", unread[i].Err, word)
			}
		}
	}
	if got, _ := list(work, q); !slices.Equal(got, []string{other + " in a copy"}) {
		t.Errorf("the runs of Q are %q", got)
	}
	if got, unread := list("", p); !slices.Equal(got, want[1:2]) || unread != nil {
		t.Errorf("with no work folder: %q, %v", got, unread)
	}
	if got, _ := list(work, filepath.Join(Root(work, first), "studio")); !slices.Equal(got, want[:1]) {
		t.Errorf("the runs of a copy's folder are %q", got)
	}
	if got, unread := list(t.TempDir(), t.TempDir()); got != nil || unread != nil {
		t.Errorf("of nothing: %q, %v", got, unread)
	}

	// A folder of copies that cannot be read hides no run in place.
	odd := t.TempDir()
	put(t, filepath.Join(odd, "runs"), "a file")
	if got, unread := list(odd, p); !slices.Equal(got, want[1:2]) || len(unread) != 1 || !strings.Contains(unread[0].Err.Error(), filepath.Join(odd, "runs")) {
		t.Errorf("with copies that cannot be read: %q, %v", got, unread)
	}

	// The run in place comes first when a copy holds the same id: both are there.
	inPlace(t, noted(t, work, p, second), second)
	if got, _ := list(work, p); !slices.Equal(got, []string{want[0], want[1], second + " in a copy", want[2]}) {
		t.Errorf("with one id in two places: %q", got)
	}
}

// aged sets the time of every file and folder under dir.
func aged(t *testing.T, dir string, at time.Time) {
	t.Helper()
	if err := filepath.WalkDir(dir, func(p string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(p, at, at)
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSurveyOfAWorkFolder(t *testing.T) {
	t.Parallel()
	const (
		whole    = "20261225-100000-aaaaaa"
		half     = "20261225-110000-bbbbbb" // no copy.json, no records
		unbegun  = "20261225-120000-cccccc" // a copy.json, no run.json
		damaged  = "20261225-130000-dddddd" // records, no copy.json
		unread   = "20261225-140000-eeeeee" // records, a copy.json that does not parse
		unknown  = "20261225-150000-ffffff" // no records, a copy.json that does not parse
		elsewhat = "20261225-160000-000000" // a copy.json, and the records of another run alone
		bare     = "20261225-170000-111111" // a run's folder with no run.json, and no copy.json
	)
	now := time.Now()
	work := t.TempDir()
	copied := noted(t, work, "/p", whole)
	inPlace(t, copied, whole)
	put(t, filepath.Join(copied, "big"), strings.Repeat("x", 5000))
	if err := os.Symlink("/etc", filepath.Join(copied, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(Root(work, half), "studio"), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(Root(work, half), Making), `{"version":1,"run":"`+half+`","project":"/p","name":"studio"}`)
	run(t, Root(work, half), "init", "-q", noted(t, work, "/p", unbegun))
	inPlace(t, filepath.Join(Root(work, damaged), "studio"), damaged)
	inPlace(t, filepath.Join(Root(work, unread), "studio"), unread)
	put(t, filepath.Join(Root(work, unread), File), "{")
	put(t, filepath.Join(Root(work, unknown), File), "{")
	inPlace(t, noted(t, work, "/p", elsewhat), whole)
	if err := os.MkdirAll(filepath.Join(Root(work, bare), "studio", ".factory", "runs", bare), 0o755); err != nil {
		t.Fatal(err)
	}
	// ygg made no folder in runs/ whose name is no run id.
	put(t, filepath.Join(Root(work, "my-notes"), "file"), "")
	inPlace(t, filepath.Join(Root(work, "my-runs"), "studio"), whole)
	push := filepath.Join(work, "push", "x1")
	put(t, filepath.Join(push, "HEAD"), "")

	see := func() Survey {
		t.Helper()
		s, err := Look(t.Context(), work, now)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	var dirs []string
	for _, id := range []string{damaged, unread, unknown, elsewhat, bare} {
		dirs = append(dirs, Root(work, id))
	}
	for _, c := range []struct {
		name         string
		age          time.Duration
		left, pushes []string
	}{
		{"two days ago", 48 * time.Hour, []string{Root(work, half), Root(work, unbegun)}, []string{push}},
		{"a minute ago", time.Minute, nil, nil},
	} {
		aged(t, filepath.Join(work, "push"), now.Add(-c.age))
		for _, id := range []string{half, unbegun, damaged, unread, unknown, elsewhat, bare, "my-notes", "my-runs"} {
			aged(t, Root(work, id), now.Add(-c.age))
		}
		s := see()
		if s.Copies != 1 || s.Bytes < 5000 || s.Bytes > 6000 {
			t.Errorf("%s: %d copies of %d bytes, want 1 of a little over 5000", c.name, s.Copies, s.Bytes)
		}
		if !slices.Equal(s.Left, c.left) {
			t.Errorf("%s: left behind are %q, want %q", c.name, s.Left, c.left)
		}
		if !slices.Equal(s.Pushes, c.pushes) {
			t.Errorf("%s: left behind in push/ are %q, want %q", c.name, s.Pushes, c.pushes)
		}
		if !slices.Equal(s.Damaged, dirs) {
			t.Errorf("%s: damaged are %q, want %q", c.name, s.Damaged, dirs)
		}
	}

	// One new file deep in an old folder says that something goes on there.
	aged(t, Root(work, unbegun), now.Add(-48*time.Hour))
	put(t, filepath.Join(Root(work, unbegun), "studio", ".git", "objects", "pack", "new"), "")
	if s := see(); len(s.Left) != 0 || !slices.Equal(s.Damaged, dirs) {
		t.Errorf("a folder that changed now is named: %q, damaged %q", s.Left, s.Damaged)
	}
	if s, err := Look(t.Context(), t.TempDir(), now); err != nil || s.Copies != 0 || s.Left != nil || s.Damaged != nil {
		t.Errorf("an empty work folder: %+v, %v", s, err)
	}
}
