package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// In a run of several parts each part starts from the default branch of its repository, as last fetched, and gets the files that it
// needs of the others as they were merged (change changes-across-repositories, R12 and R13).

// maxMergedFiles bounds the files that a part gets, all of them together.
const maxMergedFiles = 4 << 20

// startPart moves the leaf of the part at index at to the commit it starts from, looks again at what the part waits for, and records the
// start when that is still nothing. Start is written last, so a part whose start was stopped is started again. It returns what the part
// waits for after all.
func startPart(ctx context.Context, r *run.Run, at int) ([]Wait, error) {
	s := r.State
	part := &s.Parts[at]
	own, err := operatorsPin(ctx, r, part.Repository)
	if err != nil {
		return nil, err
	}
	if waits := cannotStart(r, part.Repository, own); len(waits) > 0 {
		return waits, nil
	}
	if err := moveLeaf(ctx, r, part.Repository, own); err != nil {
		return nil, fmt.Errorf("in the run's copy of it, %s: %w", quotedName(filepath.Join(r.Project, filepath.FromSlash(part.Repository))), err)
	}
	// The go.mod is that of the same commit, whatever was fetched meanwhile.
	waits, reads, err := waitsOf(ctx, r, *part, own)
	if err != nil || len(waits) > 0 {
		return waits, err
	}
	part.Start, part.From, part.Reads, part.On, part.Waits = own.Head, own.Branch(), reads, builtOnLanded(r, *part), nil
	if err := r.Save(); err != nil {
		return nil, err
	}
	reached("start: the state is written")
	r.Starts = append(r.Starts, startSaid(*part))
	return nil, nil
}

// builtOnLanded are the parts whose landed commit is enough for part, and that are to be merged before it.
func builtOnLanded(r *run.Run, part run.PartRecord) []string {
	var out []string
	for _, n := range part.Needs {
		if !waitsForMerge(r.Setup.Project.Umbrella, part.Repository, n) && !slices.Contains(out, n.Repository) {
			out = append(out, n.Repository)
		}
	}
	return out
}

// moveLeaf puts main and the run's branch of the leaf of repository at the head of own, which it fetches from the operator's repository.
// It refuses a leaf in which the run did something: that would be lost.
func moveLeaf(ctx context.Context, r *run.Run, repository string, own runcopy.Pin) error {
	release, err := lock.Take(r.LockFile(repository))
	if err != nil {
		return err
	}
	defer release()
	l, err := r.Leaf(repository)
	if err != nil {
		return err
	}
	was, ok := r.State.Leaves[repository]
	if !ok {
		return errors.New("the run has no record of its repository")
	}
	if err := l.Guard(); err != nil {
		return err
	}
	if changed, err := l.Git(ctx, "status", "--porcelain"); err != nil {
		return err
	} else if changed != "" {
		return fmt.Errorf("there are changes that are not committed:\n%s", metrics.Clean(changed))
	}
	main, err := l.Rev(ctx, "refs/heads/main")
	if err != nil {
		return err
	}
	if err := runcopy.FetchIntoCopy(ctx, own.GitDir, own.Head, r.Setup.Repos[repository].GitDir); err != nil {
		return err
	}
	reached("start: the commit is there")
	if work, err := l.Git(ctx, "rev-list", "--max-count=1", main, "HEAD", "^"+own.Head, "^"+was.Base); err != nil {
		return err
	} else if work != "" {
		return fmt.Errorf("there is the commit %.12s from before the part, which its default branch does not have", work)
	}
	// The record comes first: a resume puts the branch where it says, and finds nothing to set aside.
	rec, err := r.LeafRecordAt(ctx, repository, own.Head)
	if err != nil {
		return err
	}
	r.State.Leaves[repository] = rec
	if err := r.Save(); err != nil {
		return err
	}
	reached("start: the leaf is recorded")
	if err := moveMain(ctx, l, own.Head, main); err != nil {
		return err
	}
	reached("start: main moved")
	if err := l.Reset(ctx, rec.Branch, own.Head); err != nil {
		return err
	}
	reached("start: the branch moved")
	return nil
}

// cannotStart is the line for a part whose own repository has no commit to start from, none when it has one.
func cannotStart(r *run.Run, repository string, own runcopy.Pin) []Wait {
	approve := r.State.Command("run approve", string(gungnir.GatePartDone))
	line := func(why string, commands ...string) []Wait {
		return []Wait{{Repository: repository, Do: why + " Then run: " + inOrder(append(commands, approve))}}
	}
	branch := "heads/" + own.Default // as own.Lacks names it
	if own.Origin {
		branch = "remotes/" + own.Branch()
	}
	lacks := metrics.Clean(strings.Replace(own.Lacks, branch, quotedName(branch), 1))
	switch {
	case own.GitDir == "":
		return line("it is not checked out in the project, so its part cannot start. This checks it out.",
			shell.Line("git", "-C", cmp.Or(r.Operator, r.Project), "submodule", "update", "--init", "--", repository))
	case own.Fetch != "":
		return line(fmt.Sprintf("it %s, so its part cannot start. If that commit was never merged there, merge it first.", lacks),
			shell.Line(slices.Concat([]string{"git", "-C", folderOf(r, repository)}, strings.Fields(own.Fetch))...))
	case own.HeadGone():
		return line(fmt.Sprintf("it %s, so its part cannot start. Its default branch may have another name now, which this asks.", lacks),
			shell.Line(slices.Concat([]string{"git", "-C", folderOf(r, repository)}, runcopy.SetHead)...))
	case own.Lacks != "":
		return line(fmt.Sprintf("it %s, so its part cannot start. Put that right in %s.", lacks, quotedName(folderOf(r, repository))))
	}
	return nil
}

// startOf is the part of repository when it has started and no task of it has, else nil.
func startOf(s *run.State, repository string) *run.PartRecord {
	i := slices.IndexFunc(s.Parts, func(p run.PartRecord) bool { return p.Repository == repository && p.Start != "" })
	if i < 0 || slices.ContainsFunc(s.Features, func(f schema.FeatureRecord) bool {
		return f.Layer == repository && f.Status != schema.TaskTodo
	}) {
		return nil
	}
	return &s.Parts[i]
}

// startSaid says which commit part took, and of which branch: git can still have the old name of one that was renamed. Nothing was fetched for it, and the first part has no stop at which a person is told to fetch.
func startSaid(part run.PartRecord) string {
	return fmt.Sprintf("the part %q started from %.12s, the head of %s as last fetched", part.Repository, part.Start, quotedName(part.From))
}

// filesOf is where part reads the files of each repository that it needs, and what has to be put right when one cannot be given. A
// repository whose merge is not recorded yet is left out.
func filesOf(ctx context.Context, r *run.Run, part run.PartRecord) (waits []Wait, reads []run.PartRead, err error) {
	left := int64(maxMergedFiles)
	for _, repository := range neededRepositories(part) {
		files := filesFrom(part, repository)
		if len(files) == 0 {
			continue
		}
		commit, merge := "", true
		if i := slices.IndexFunc(r.State.Parts, func(p run.PartRecord) bool { return p.Repository == repository }); i >= 0 {
			commit = r.State.Parts[i].Merged
		}
		if leaf := r.State.Leaves[repository]; commit == "" && (leaf.Landed == "" || leaf.Landed == leaf.Base) { // it changed nothing
			commit, merge = leaf.Base, false
		}
		if commit == "" {
			continue
		}
		pin, err := operatorsPin(ctx, r, repository)
		if err != nil {
			return nil, nil, err
		}
		_, why, err := readFiles(ctx, pin, commit, files, &left)
		if err != nil {
			return nil, nil, err
		}
		if why != "" {
			waits = append(waits, Wait{Repository: repository, Do: noFile(r, part, repository, commit, why, merge, pin)})
			continue
		}
		reads = append(reads, run.PartRead{Repository: repository, Commit: commit})
	}
	if len(waits) > 0 {
		return waits, nil, nil
	}
	return nil, reads, nil
}

// noFile is what a person does about a file that part needs of repository, and that cannot be given.
func noFile(r *run.Run, part run.PartRecord, repository, commit, why string, merge bool, pin runcopy.Pin) string {
	said := fmt.Sprintf("%q gets files from it, and at %.12s %s.", part.Repository, commit, why)
	if !merge {
		return said + " This run changed nothing there, and cannot go on with that part: start a new run."
	}
	name := r.State.Command("run approve", string(gungnir.GatePartDone), "--merged", repository+"=<commit>")
	return said + " Put that right there with a change of its own, merge it, and give the last commit of it as <commit>. With that you also say that the plan still holds. Then run: " +
		inOrder(append(fetchOf(r, repository, pin), name))
}

// filesFrom are the files that part needs of repository, each once, in the order of the plan.
func filesFrom(part run.PartRecord, repository string) []string {
	var files []string
	for _, n := range part.Needs {
		for _, f := range n.Files {
			if n.Repository == repository && !slices.Contains(files, f) {
				files = append(files, f)
			}
		}
	}
	return files
}

// readFiles reads the files at commit, and takes their size from left. why says of the first that cannot be given what is wrong.
func readFiles(ctx context.Context, pin runcopy.Pin, commit string, files []string, left *int64) (docs []document, why string, err error) {
	if pin.GitDir == "" {
		return nil, "", errors.New("the repository is not there")
	}
	for _, f := range files {
		name := metrics.Clean(quotedName(f))
		data, err := pin.FileWithin(ctx, commit, f, *left)
		switch {
		case errors.Is(err, runcopy.ErrNoFile):
			return nil, name + " is no regular file", nil
		case errors.Is(err, runcopy.ErrFileTooLarge):
			return nil, fmt.Sprintf("%s makes all of them together larger than %d MiB", name, maxMergedFiles>>20), nil
		case err != nil:
			return nil, "", fmt.Errorf("the file %s at %.12s: %w", name, commit, err)
		}
		*left -= int64(len(data))
		docs = append(docs, document{f, data})
	}
	return docs, "", nil
}

// mergedFiles are the files of one repository for a session. It is what a caller of promptFor puts in
// extra[schema.SourceMergedFiles], as a JSON list.
type mergedFiles struct {
	Repository string            `json:"repository"`
	Commit     string            `json:"commit"`
	Files      []string          `json:"files"`
	Data       map[string][]byte `json:"data"`
}

// withMergedFiles puts the files that the part of node n's task needs into extra, when the session of n (its reviewer rv, when set)
// declares merged_files. They are read at the commits that the start of the part recorded.
func withMergedFiles(ctx context.Context, r *run.Run, n schema.Node, rv *schema.Reviewer, extra map[string]string) error {
	if !slices.Contains(sessionInputs(n, rv), schema.SourceMergedFiles) {
		return nil
	}
	all := []mergedFiles{}
	if i := slices.IndexFunc(r.State.Parts, func(p run.PartRecord) bool { return p.Repository == n.Repo }); i >= 0 {
		part, left := r.State.Parts[i], int64(maxMergedFiles)
		for _, read := range part.Reads {
			pin, err := operatorsPin(ctx, r, read.Repository)
			if err != nil {
				return &nodeFailure{err}
			}
			m := mergedFiles{Repository: read.Repository, Commit: read.Commit, Files: filesFrom(part, read.Repository), Data: map[string][]byte{}}
			docs, why, err := readFiles(ctx, pin, read.Commit, m.Files, &left)
			if err == nil && why != "" {
				err = errors.New(why)
			}
			if err != nil {
				return &nodeFailure{fmt.Errorf("the files that %q needs of %q: %w", part.Repository, read.Repository, err)}
			}
			for _, d := range docs {
				m.Data[d.path] = d.data
			}
			all = append(all, m)
		}
	}
	raw, err := json.Marshal(all)
	if err != nil {
		return err
	}
	extra[schema.SourceMergedFiles] = string(raw)
	return nil
}

// mergedFilesBody writes the files of extra into the session's input folder, each at the path of its repository and its own, and
// returns the section that names them, or says that there are none.
func mergedFilesBody(who string, extra map[string]string, files *inputFolder) (string, error) {
	raw, ok := extra[schema.SourceMergedFiles]
	if !ok {
		return "", missingInput(who, schema.SourceMergedFiles)
	}
	var all []mergedFiles
	if err := json.Unmarshal([]byte(raw), &all); err != nil {
		return "", &nodeFailure{fmt.Errorf("node %s needs %s: %w", who, schema.SourceMergedFiles, err)}
	}
	if len(all) == 0 {
		return "None: the plan names no file of another repository that this one needs from a merge.\n", nil
	}
	var docs []document
	for _, m := range all {
		for _, f := range m.Files {
			docs = append(docs, document{path.Join(filepath.ToSlash(m.Repository), f), m.Data[f]})
		}
	}
	at, err := files.writeFolder(schema.SourceMergedFiles, docs)
	if err != nil {
		return "", &nodeFailure{fmt.Errorf("node %s needs %s: %w", who, schema.SourceMergedFiles, err)}
	}
	var b strings.Builder
	b.WriteString("Your repository needs these files of other repositories. They are in your leaf as they were merged there. Odin wrote them for this session.\n\n")
	for _, m := range all {
		fmt.Fprintf(&b, "- Of %q, at the commit %.12s:\n", m.Repository, m.Commit)
		for _, f := range m.Files {
			fmt.Fprintf(&b, "  - %s\n", metrics.Clean(path.Join(at, filepath.ToSlash(m.Repository), f)))
		}
	}
	b.WriteString("\nBuild against what they say. Where your repository keeps a copy of one, copy the file whole and never retype it. " +
		"The files are not part of the leaf: do not change them, do not import from them or link to them. They are removed after the session.\n")
	return b.String(), nil
}
