package run

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/ouroboric-dev/odin/internal/snapshot"
)

// The cap of the input project (change graph spec §3.3): a copy of a project over either fails the node before its
// session starts. The yggdrasil umbrella with its four engine leaves was about 19 MB in 2,288 files on 2026-12-12.
const (
	MaxProjectBytes = 64 << 20
	MaxProjectFiles = 10000
)

// ProjectCap is the cap of a run's project copies. The zero value, a run's, is MaxProjectBytes and MaxProjectFiles; a
// test lowers it through Setup.ProjectCap.
type ProjectCap struct {
	Bytes int64
	Files int
}

// ProjectTooLargeError is a project whose committed files are over the cap of its copy: Bytes in Files files, against
// the cap of MaxBytes and MaxFiles.
type ProjectTooLargeError struct {
	Bytes    int64
	Files    int
	MaxBytes int64
	MaxFiles int
}

func (e *ProjectTooLargeError) Error() string {
	return fmt.Sprintf("the project's committed files are %d bytes in %d files, over the cap of its copy: %d bytes and %d files",
		e.Bytes, e.Files, e.MaxBytes, e.MaxFiles)
}

// projectCap is the run's cap, the constants unless a test lowered it.
func (s *Setup) projectCap() (int64, int) {
	bytes, files := s.ProjectCap.Bytes, s.ProjectCap.Files
	if bytes <= 0 {
		bytes = MaxProjectBytes
	}
	if files <= 0 {
		files = MaxProjectFiles
	}
	return bytes, files
}

// ExportProject writes the copy of the input project to dst (change graph spec §3.3): the committed files of the project
// and of each umbrella below it at its HEAD, and each leaf's at the commit its umbrella records, with no .git, nothing a working copy ignores
// and no unlisted submodule, by the export the grade uses (snapshotSources, snapshot.Export), with no release. It
// counts first (snapshot.Size) and writes nothing for a project over the cap: a *ProjectTooLargeError. A committed
// link is refused by the export, which names it. A copy that fails leaves no dst. It returns the umbrella's commit
// and each leaf's, by its path from the project.
func (r *Run) ExportProject(ctx context.Context, dst string) (umbrellaCommit string, leaves map[string]string, err error) {
	sources, err := r.snapshotSources(ctx, wholeTree, nil)
	if err != nil {
		return "", nil, &SnapshotError{err}
	}
	// The umbrella is taken at the commit named here, so the prompt names the commit the copy holds.
	if sources[0].Rev, err = sources[0].Repo.Run(ctx, "rev-parse", "--verify", "HEAD^{commit}"); err != nil {
		return "", nil, &SnapshotError{err}
	}
	bytes, files, err := snapshot.Size(ctx, sources)
	if err != nil {
		return "", nil, &SnapshotError{err}
	}
	if maxBytes, maxFiles := r.Setup.projectCap(); bytes > maxBytes || files > maxFiles {
		return "", nil, &ProjectTooLargeError{Bytes: bytes, Files: files, MaxBytes: maxBytes, MaxFiles: maxFiles}
	}
	if err := snapshot.Export(ctx, dst, sources); err != nil {
		return "", nil, &SnapshotError{errors.Join(err, os.RemoveAll(dst))}
	}
	leaves = map[string]string{}
	for _, s := range sources {
		if !s.Umbrella {
			leaves[s.Rel] = s.Rev
		}
	}
	return sources[0].Rev, leaves, nil
}
