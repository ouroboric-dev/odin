package run

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/odin/internal/design"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/tree"
)

// designDir is where the project keeps its run's copy of the design input, from the project (spec §4.1).
const designDir = ".factory/design"

// DesignDir is the project's copy of the design input of its run, which only Odin writes.
func DesignDir(project string) string { return filepath.Join(project, designDir) }

// loadDesign reads and checks the run's design input: the folder the operator named, or, on a resume, the project's
// copy. A graph pack that declares it needs one is refused without it, before any session starts (spec §4.1).
func (s *Setup) loadDesign(o Options) error {
	dir := o.Design
	if o.Resume != nil {
		if o.Resume.DesignSHA256 == "" {
			return nil
		}
		dir = filepath.Join(s.Project.Dir, designDir)
	}
	if dir == "" {
		if s.GraphPack.Pack.DesignInput {
			return fmt.Errorf("the graph %s needs a design input: name the folder of the company's identity (tokens.json, tokens.css, fonts.css, the fonts, logo/ and reference/) with --design", s.GraphPack.Name)
		}
		return nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if s.Design, err = design.Load(abs); err != nil {
		if o.Resume != nil {
			return errors.Join(errors.New("the design input changed since the run started; start a new run"), err)
		}
		return err
	}
	return nil
}

// leafDesignDir is where a leaf of a realm with leaf.ui keeps its design, from its top.
const leafDesignDir = "design"

// noDesign is why a leaf with no design/ has no hash.
const noDesign = "there is no design/"

// DesignHash is the hash that the checks of the leaf at repo compare its design/ with: the one of the run's design input,
// for every leaf, or without one the leaf's own (LeafRecord.DesignSHA256). "" is none.
func (s *State) DesignHash(repo string) string {
	if s.DesignSHA256 != "" {
		return s.DesignSHA256
	}
	return s.Leaves[repo].DesignSHA256
}

// isWebsite says whether the leaves of the realm rl have a user interface, and so a design/.
func isWebsite(rl *realm.Realm) bool { return rl.Pack.Leaf != nil && rl.Pack.Leaf.UI }

// designNotes is what the start of a run says about the design/ of the project's websites, on one line each: which it
// cannot read, with the reason, and with no design input also that it cannot change one, and which are not sound or not
// checked out. A task may never touch such a website, so none of it stops the start: a website that cannot be read stops
// the run when it joins (LeafRecordAt), or with a design input at its first check (DesignProblem). It checks out nothing.
func (s *Setup) designNotes(ctx context.Context) []string {
	var notes, away, none []string
	sites := 0
	for _, p := range s.projectLeaves() {
		if slices.Contains(s.Create, p) {
			continue
		}
		rl, err := s.RealmOf(p)
		if err != nil || !isWebsite(rl) {
			continue // Prepare refused a leaf with no realm
		}
		sites++
		n, err := tree.Locate(ctx, s.Root, filepath.Join(s.ProjectPath, p))
		if err == nil && !n.Present {
			away = append(away, p)
			continue
		}
		var hash, why string
		if err == nil {
			hash, why, err = ownDesign(ctx, n, "main")
		}
		switch {
		case err != nil:
			notes = append(notes, fmt.Sprintf("The design/ of the website %s cannot be read, and the run stops if a task works there: %s", p, oneLine(err)))
		case s.Design != nil:
		case why == noDesign:
			none = append(none, p)
		case hash == "":
			notes = append(notes, fmt.Sprintf("The website %s has no sound design/ on main, so each task there fails its design check: %s. Commit a whole design input at design/ to main, then start a new run.", p, why))
		}
	}
	if sites == 0 || s.Design != nil {
		return notes
	}
	var lists []string
	if len(away) > 0 {
		lists = append(lists, "Not checked out, so nobody has looked at their design/ yet (the run does when a task works there): "+strings.Join(away, ", ")+".")
	}
	if len(none) > 0 {
		lists = append(lists, "With no design/ on main, so each task there fails its design check: "+strings.Join(none, ", ")+". Commit a whole design input at design/ to main, then start a new run.")
	}
	return slices.Concat([]string{"This run has no design input, so it cannot change design/ of a website: each is checked against the design/ of the commit that its branch starts from. To change one, change it on main yourself first, then start a new run."}, lists, notes)
}

// oneLine is the text of err on one line.
func oneLine(err error) string { return strings.Join(strings.Fields(err.Error()), " ") }

// DesignProblem says on one line why the design/ of commit, of the leaf at repo of the realm rl, is not the one that the
// leaf is judged by (State.DesignHash), or "" when it is. It reads the commit with git. A leaf
// that is no website, or that has no hash, has none to hold: the realm's check judges that one.
func (r *Run) DesignProblem(ctx context.Context, rl *realm.Realm, repo, commit string) (string, error) {
	want := r.State.DesignHash(repo)
	if want == "" || !isWebsite(rl) {
		return "", nil
	}
	got, why, err := ownDesign(ctx, r.Setup.Repos[repo], commit)
	switch {
	case err != nil:
		return "", fmt.Errorf("%s: its design/ at %s cannot be read: %w", repo, commit, err)
	case got == want:
		return "", nil
	case got != "":
		why = fmt.Sprintf("the run records sha256:%s for design/, and the commit has sha256:%s", want, got)
	}
	return why, nil
}

// LeftMain is the commit where the run last left the leaf's main: its last landing, else init's copy of the design input,
// else where the run took the leaf.
func (l LeafRecord) LeftMain() string { return cmp.Or(l.Landed, l.DesignCopied, l.Base) }

// DesignMoved is the commit that changed design/ on main, the commit of main of the leaf at repo, since the run last left
// it (LeafRecord.LeftMain), or "" when none did. That is a person's change, which the run must not undo: Odin's
// own copy of the design input, and any change to the design that the leaf is judged by, is none.
func (r *Run) DesignMoved(ctx context.Context, rl *realm.Realm, repo, main string) (string, error) {
	rec, ok := r.State.Leaves[repo]
	if !ok || !isWebsite(rl) {
		return "", nil
	}
	l, err := r.Leaf(repo)
	if err != nil {
		return "", err
	}
	was := rec.LeftMain()
	before, err := l.Git(ctx, "ls-tree", was, "--", leafDesignDir)
	if err != nil {
		return "", err
	}
	now, err := l.Git(ctx, "ls-tree", main, "--", leafDesignDir)
	if err != nil || now == before {
		return "", err
	}
	if r.State.DesignHash(repo) != "" {
		if why, err := r.DesignProblem(ctx, rl, repo, main); err != nil || why == "" {
			return "", err
		}
	}
	commit, err := l.Git(ctx, "log", "-1", "--format=%H", was+".."+main, "--", leafDesignDir)
	return cmp.Or(commit, main), err
}

// ownDesign is the hash of the design/ that the leaf n has at commit, as design.Load gives it for a folder with these
// files. When it has none that Load would take, the hash is "" and why says on one line what is wrong, with the file. It is
// an error when git cannot read the commit.
func ownDesign(ctx context.Context, n tree.Node, commit string) (hash, why string, err error) {
	repo, err := git.OpenForeign(ctx, n.GitDir, n.Dir)
	if err != nil {
		return "", "", err
	}
	entries, err := repo.Tree(ctx, commit, leafDesignDir, git.Limits{Files: design.MaxFiles, Bytes: design.MaxBytes})
	var mode *git.ModeError
	var name *git.PathError
	var limit *git.LimitError
	switch {
	case errors.As(err, &mode) || errors.As(err, &name) || errors.As(err, &limit):
		return "", oneLine(err), nil
	case err != nil:
		return "", "", err
	case len(entries) == 0:
		return "", noDesign, nil
	case entries[0].Name == leafDesignDir:
		return "", "design is a file, not a folder", nil
	}
	files := map[string][]byte{}
	err = repo.ReadBlobs(ctx, entries, func(e git.Entry, data []byte) error {
		files[strings.TrimPrefix(e.Name, leafDesignDir+"/")] = data
		return nil
	})
	if err != nil {
		return "", "", err
	}
	in, err := design.FromFiles(leafDesignDir, files)
	if err != nil {
		return "", oneLine(err), nil
	}
	return in.SHA256, "", nil
}
