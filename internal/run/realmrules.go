package run

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
)

// The rules of a realm (change given-up-tasks, spec §4.2): the rules file of the realm's template, which every leaf
// of the realm starts with and its agents follow. The authors of the spec and the plan read it through the
// realm_rules input, from the realm itself, so no prompt holds a copy that can grow old.

// RulesFile is the name of a realm's rules file, in the folder its template names.
const RulesFile = "AGENTS.md"

// MaxRealmRules is the most bytes of a rules file that a session is given. A longer one fails the node: a realm's
// rules are not cut.
const MaxRealmRules = 32 << 10

// RealmRules is the rules of one realm, as a session of the run is given them.
type RealmRules struct {
	Name, Version string
	File          string // the rules file's path in the realm, with slashes
	Text          string // the file's text, whole; "" without Found
	Found         bool   // the template holds the file
	Standalone    bool   // this part is the realm's standalone shape
	Shapes        bool   // the realm's pack gives a leaf two shapes (it has leaf.standalone)
}

// BuildRealms returns the names, sorted, of the build realms a run can make leaves from before its spec names any:
// the realms the run loaded that hold a leaf recipe, and the ones the operator's realms folder holds. A folder of the
// store that holds no pack, or a pack under another name (which no leaf can pin by the folder's name), is no realm
// of it; a pack that can't be read is an error. A runtime realm and a graph pack with no recipe build no leaf.
func (s *Setup) BuildRealms() ([]string, error) {
	packs, err := s.buildPacks()
	if err != nil {
		return nil, err
	}
	return slices.Sorted(maps.Keys(packs)), nil
}

// RuntimeRealm is a runtime realm a run names: one whose pack has no leaf recipe and has provides or a product.
type RuntimeRealm struct{ Name, Version string }

// RuntimeRealms returns the runtime realms the run loaded and those of the operator's realms folder, sorted by name,
// each once. No rules file is read for them and no hash is kept. When the project's umbrella pins a runtime realm,
// that realm alone is named, at its pinned version, and the realms folder is not scanned; one that can't be loaded
// at that version is an error. The pin is the umbrella's, never s.Runtime, which the spec's leaves file can set.
func (s *Setup) RuntimeRealms() ([]RuntimeRealm, error) {
	if u := s.Project.Umbrella; u != nil {
		if pin, ok := u.RuntimePin(); ok {
			rl, err := s.loadRealm(pin.Realm)
			if err != nil {
				return nil, fmt.Errorf("the realm %s can't be loaded: %w", pin.Realm, err)
			}
			if rl.Version != pin.Version {
				return nil, fmt.Errorf("the realm %s can't be loaded: the pin names version %s, the realm is at %s", pin.Realm, pin.Version, rl.Version)
			}
			return []RuntimeRealm{{Name: pin.Realm, Version: pin.Version}}, nil
		}
	}
	packs, err := s.packsWhere(func(p *schema.Pack) bool {
		return p.Leaf == nil && (len(p.Provides) > 0 || p.Product != nil)
	})
	if err != nil {
		return nil, err
	}
	var out []RuntimeRealm
	for _, name := range slices.Sorted(maps.Keys(packs)) {
		out = append(out, RuntimeRealm{Name: name, Version: packs[name].Version})
	}
	return out, nil
}

// buildPacks are the packs of the build realms BuildRealms names, by name: a loaded realm's own, else the store's.
func (s *Setup) buildPacks() (map[string]*schema.Pack, error) {
	return s.packsWhere(func(p *schema.Pack) bool { return p.Leaf != nil })
}

// packsWhere are the packs that keep accepts, by realm name: a loaded realm's own, else the store's.
func (s *Setup) packsWhere(keep func(*schema.Pack) bool) (map[string]*schema.Pack, error) {
	packs := map[string]*schema.Pack{}
	if s.Realms != nil {
		for name, rl := range s.Realms.Realms {
			if keep(rl.Pack) {
				packs[name] = rl.Pack
			}
		}
	}
	if s.store != nil {
		entries, err := os.ReadDir(s.store.Dir)
		if err != nil {
			return nil, fmt.Errorf("the realms folder: %w", err)
		}
		for _, e := range entries {
			if !e.IsDir() || !gungnir.ValidRealm(e.Name()) || packs[e.Name()] != nil {
				continue
			}
			p, err := schema.LoadPack(filepath.Join(s.store.Dir, e.Name()))
			switch {
			case errors.Is(err, fs.ErrNotExist):
				continue
			case err != nil:
				return nil, err
			}
			if p.Name == e.Name() && keep(p) {
				packs[e.Name()] = p
			}
		}
	}
	return packs, nil
}

// RealmRules reads the rules of the build realm called name: one the run loaded, else the one the realm store holds,
// loaded as a run loads a realm (hashed first, so a symlink in it is refused before anything is read). It keeps the
// file's hash in run.json beside the prompts', under <realm>:<path>, and refuses with a *ChangedError a file whose
// bytes are not the ones an earlier session of the run was given: a run uses one set of instructions (ruling R56).
// A template with no rules file is not an error (Found is false), and is kept as an empty file, so one that appears
// later is a change. A file over MaxRealmRules, or one that is not a regular file, is an error that names it.
func (r *Run) RealmRules(name string) (RealmRules, error) { return r.ShapeRules(name, false) }

// ShapeRules is RealmRules for one shape of the realm's leaf: the standalone shape's template when standalone is
// true, the leaf's own otherwise. Asking for the standalone shape of a realm whose pack has none is an error.
func (r *Run) ShapeRules(name string, standalone bool) (RealmRules, error) {
	rl, err := r.Setup.loadRealm(name)
	if err != nil {
		return RealmRules{}, fmt.Errorf("the realm %s can't be loaded: %w", name, err)
	}
	if rl.Pack.Leaf == nil {
		return RealmRules{}, fmt.Errorf("the realm %s builds no leaf (its pack.yaml names no leaf), so it has no rules for a leaf's agents", name)
	}
	template := rl.Pack.Leaf.Template
	if standalone {
		if rl.Pack.Leaf.Standalone == nil {
			return RealmRules{}, fmt.Errorf("the realm %s has no standalone shape of its leaf (its pack.yaml has no leaf.standalone)", name)
		}
		template = rl.Pack.Leaf.Standalone.Template
	}
	out := RealmRules{Name: rl.Name, Version: rl.Version, File: path.Join(filepath.ToSlash(template), RulesFile),
		Standalone: standalone, Shapes: rl.Pack.Leaf.Standalone != nil}
	if !filepath.IsLocal(filepath.FromSlash(out.File)) {
		return RealmRules{}, fmt.Errorf("the rules file %q of the realm %s is not inside the realm", out.File, name)
	}
	abs := filepath.Join(rl.Dir, filepath.FromSlash(out.File))
	var b []byte
	switch st, err := os.Lstat(abs); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return RealmRules{}, err
	case !st.Mode().IsRegular():
		return RealmRules{}, fmt.Errorf("the rules file %s is %s, not a regular file", abs, st.Mode().Type())
	case st.Size() > MaxRealmRules:
		return RealmRules{}, tooLong(abs, st.Size())
	default:
		if b, err = os.ReadFile(abs); err != nil {
			return RealmRules{}, err
		}
		if len(b) > MaxRealmRules {
			return RealmRules{}, tooLong(abs, int64(len(b)))
		}
		out.Found, out.Text = true, string(b)
	}
	if r.State.PromptSHA256 == nil {
		r.State.PromptSHA256 = map[string]string{}
	}
	if err := r.State.keep(r.State.PromptSHA256, "rules file", promptKey(rl.Name, out.File), sum(b)); err != nil {
		return RealmRules{}, err
	}
	return out, nil
}

func tooLong(file string, size int64) error {
	return fmt.Errorf("the rules file %s is %d bytes, over 32 KB (%d): a realm's rules are given whole, not cut, so shorten the file", file, size, MaxRealmRules)
}
