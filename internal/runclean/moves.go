package runclean

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/ledger"
	"github.com/ouroboric-dev/odin/internal/run"
)

const submodule = "160000" // git's mode of a pointer

// isMove reports whether commit, in the project below r, is one with which the run moved pointers, and so no work: it has one parent, it
// changes nothing but pins of leaves that the copy has there, and the run's records name it. The ledger names it, or each new pin is
// the commit that landed in its leaf. A commit is judged by itself, since what it adds a later one can take away. Each doubt says no,
// and a record that cannot be read is an error.
func (o *only) isMove(ctx context.Context, r repoIn, commit string) (bool, error) {
	parents, err := read(ctx, r, nil, "rev-parse", commit+"^@")
	if err != nil {
		return false, err
	}
	if len(strings.Fields(parents)) != 1 {
		return false, nil
	}
	diff, err := read(ctx, r, nil, "diff-tree", "-r", "-z", "--raw", "--no-abbrev", "--no-renames", "--ignore-submodules=none", parents, commit)
	if err != nil {
		return false, err
	}
	pins := map[string]string{} // the new ones, by the path of the leaf from the project
	fields := strings.Split(strings.TrimSuffix(diff, "\x00"), "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		about := strings.Fields(fields[i]) // :<mode> <mode> <object> <object> M
		at := filepath.Join(r.path, fields[i+1])
		l, ok := o.place.Copy.Leaves[at]
		if len(about) != 5 || about[0] != ":"+submodule || about[1] != submodule || !ok || l.Umbrella != r.path || l.Kind == schema.ChildUmbrella {
			return false, nil
		}
		pins[at] = about[3]
	}
	if len(pins) == 0 {
		return false, nil
	}
	dir := run.Dir(o.place.Dir, o.id)
	named, err := ledger.Has(filepath.Join(dir, "ledger.jsonl"), func(e gungnir.Event) bool {
		return e.Name == gungnir.EventPointerMoved && e.Commit == commit
	})
	if err != nil || named {
		return named, err
	}
	s, err := run.LoadStateToRead(dir)
	if err != nil {
		return false, err
	}
	for at, pin := range pins {
		if s.Leaves[at].Landed != pin {
			return false, nil
		}
	}
	return true, nil
}
