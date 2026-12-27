package run

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/services"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/tree"
)

// A project may list projects of its own, as a company lists its products. A leaf is judged by the umbrella that lists it: its realm,
// what it consumes and its runtime realm are what that umbrella says. The repositories of a run are named by their paths from the project.

// umbrella is an umbrella of the project's tree.
type umbrella struct {
	at   string // its path from the project; "" is the project itself
	node tree.Node
}

// from is the path from the project of p, a path from the umbrella.
func (u umbrella) from(p string) string { return path.Join(u.at, p) }

// umbrellas are the umbrellas of the project's tree: the project itself, as it is now, then those below it, a parent before its own.
func (s *Setup) umbrellas() []umbrella {
	if s.Project.Umbrella == nil {
		return nil
	}
	return append([]umbrella{{"", s.Project}}, s.below...)
}

// findBelow reads the umbrellas below the project. It refuses one that is not checked out, since nobody can say what it lists, and a
// repository that the tree lists twice.
func (s *Setup) findBelow(ctx context.Context) error {
	s.below = nil
	nodes, err := tree.UmbrellasBelow(ctx, s.Project)
	if err != nil {
		return err
	}
	for _, n := range nodes {
		at, err := s.fromProject(n.Path)
		if err != nil {
			return err
		}
		if !n.Present {
			above, child := s.Project.Dir, at
			for _, u := range s.below {
				if rest, in := strings.CutPrefix(at, u.at+"/"); in {
					above, child = u.node.Dir, rest
				}
			}
			return fmt.Errorf("the project %s: it is not checked out, so nobody can say which repositories it lists: run %s, then give the command again",
				at, shell.Line("git", "-C", above, "submodule", "update", "--init", "--", child))
		}
		s.below = append(s.below, umbrella{at, n})
	}
	return s.listedOnce(ctx)
}

// fromProject is the path from the project of p, a path from the root of the tree.
func (s *Setup) fromProject(p string) (string, error) {
	at, err := filepath.Rel(filepath.Join("/", s.Project.Path), filepath.Join("/", p))
	return filepath.ToSlash(at), err
}

// listedOnce refuses a repository that the project's tree lists at two paths. It would be judged by the entry whose path a plan names, and so
// the one with the weaker checks could be chosen. Two entries are one repository when they have one address.
func (s *Setup) listedOnce(ctx context.Context) error {
	type listed struct {
		at      string
		address tree.Address
	}
	var all []listed
	for _, u := range s.umbrellas() {
		repositories, err := tree.Repositories(ctx, u.node)
		if err != nil {
			return u.names(err)
		}
		for _, r := range repositories {
			here, err := s.fromProject(r.Path)
			if err != nil {
				return err
			}
			for _, a := range r.Addresses {
				if i := slices.IndexFunc(all, func(l listed) bool { return l.at != here && l.address.Same(a) }); i >= 0 {
					// No address: one can hold a password, and the person has both in .gitmodules.
					return fmt.Errorf("%s and %s are one repository. The umbrella that lists a repository says what judges it, so list it once", all[i].at, here)
				}
				all = append(all, listed{here, a})
			}
		}
	}
	return nil
}

// listing is the umbrella that lists repo, a path from the project, and repo's path from it.
func (s *Setup) listing(repo string) (u umbrella, child string, c schema.Child, ok bool) {
	for _, u := range slices.Backward(s.umbrellas()) { // the innermost first
		child := repo
		if u.at != "" {
			var in bool
			if child, in = strings.CutPrefix(repo, u.at+"/"); !in {
				continue
			}
		}
		if c, ok := u.node.Umbrella.Children[child]; ok {
			return u, child, c, true
		}
	}
	return umbrella{}, "", schema.Child{}, false
}

// UmbrellaOf is the umbrella that lists repo, a path from the project, repo's path from it, and its entry there. What the entry consumes
// are paths from that umbrella too; Consumes gives them from the project.
func (s *Setup) UmbrellaOf(repo string) (u tree.Node, child string, c schema.Child, ok bool) {
	at, child, c, ok := s.listing(repo)
	return at.node, child, c, ok
}

// part is what of the project's tree a snapshot holds: all of it, or the umbrella at the path at with its direct leaves. An umbrella
// is a product, and the acceptance check at a move judges that one alone (change changes-across-repositories, R19).
type part struct {
	whole bool
	at    string
}

var wholeTree = part{whole: true}

// productOf is the umbrella that lists repo with its direct leaves.
func (s *Setup) productOf(repo string) part {
	u, _, _, _ := s.listing(repo)
	return part{at: u.at}
}

// in reports whether the part holds what the umbrella at lists.
func (p part) in(at string) bool { return p.whole || p.at == at }

// from is the path in a snapshot of the part of the repository at repo, a path from the project.
func (p part) from(repo string) string {
	if p.whole || p.at == "" {
		return repo
	}
	return strings.TrimPrefix(repo, p.at+"/")
}

// leavesOf are the leaves of the part p, sorted, as paths from the project. A leaf that no umbrella lists yet joins the project's own.
func (s *Setup) leavesOf(p part) []string {
	return slices.DeleteFunc(s.projectLeaves(), func(leaf string) bool {
		u, _, _, _ := s.listing(leaf)
		return !p.in(u.at)
	})
}

// Above are the umbrellas from the project down to the one that lists repo, a path from the project; the project alone for a repository
// that no umbrella lists.
func (s *Setup) Above(repo string) []tree.Node {
	in, _, _, _ := s.listing(repo)
	above := []tree.Node{s.Project}
	for _, u := range s.below {
		if u.at == in.at || strings.HasPrefix(in.at, u.at+"/") {
			above = append(above, u.node)
		}
	}
	return above
}

// Consumes are the leaves that the leaf at repo consumes, as paths from the project.
func (s *Setup) Consumes(repo string) []string {
	u, _, c, _ := s.listing(repo)
	var out []string
	for _, q := range c.Consumes {
		out = append(out, u.from(q))
	}
	return out
}

// PinnedRealms are the realms that the leaves of the project's tree pin, by the leaf's path from the project; "" for a leaf that pins none.
func (s *Setup) PinnedRealms() map[string]string {
	out := map[string]string{}
	for _, u := range s.umbrellas() {
		for p, c := range u.node.Umbrella.Children {
			if c.Kind == schema.ChildLeaf {
				out[u.from(p)] = c.Realm
			}
		}
	}
	return out
}

// lists reports whether an umbrella of the project's tree lists a leaf at repo.
func (s *Setup) lists(repo string) bool {
	_, _, c, ok := s.listing(repo)
	return ok && c.Kind == schema.ChildLeaf
}

// RuntimeOf is the runtime realm of the leaf at repo: the one that its umbrella pins, or nil. A leaf that no umbrella lists yet is about
// to join the project's own.
func (s *Setup) RuntimeOf(repo string) *realm.Realm {
	u, _, _, _ := s.listing(repo)
	return s.runtimeOf(u)
}

func (s *Setup) runtimeOf(u umbrella) *realm.Realm {
	if u.at == "" {
		return s.Runtime
	}
	if p, ok := u.node.Umbrella.RuntimePin(); ok && s.Realms != nil {
		return s.Realms.Realms[p.Realm]
	}
	return nil
}

// A treePin is a pin of a leaf, or of a runtime realm, and the file that has it, as a path from the project.
type treePin struct {
	schema.Pin
	file string
}

// treePins are the pins of the leaves of every umbrella of the project's tree, and the pins of their runtime realms. The project's own
// runtime pin alone has Where schema.RuntimeWhere.
func (s *Setup) treePins() []treePin {
	var pins []treePin
	for _, u := range s.umbrellas() {
		file := u.from(schema.UmbrellaFile)
		for _, p := range u.node.Umbrella.Pins() {
			if u.node.Umbrella.Children[p.Where].Kind == schema.ChildLeaf {
				p.Where = u.from(p.Where)
				pins = append(pins, treePin{p, file})
			}
		}
		if p, ok := u.node.Umbrella.RuntimePin(); ok {
			if u.at != "" {
				p.Where += " of " + u.at
			}
			pins = append(pins, treePin{p, file})
		}
	}
	return pins
}

// projectPins are treePins. In a tree of several umbrellas, each names the file that has it, but the project's own runtime pin.
func (s *Setup) projectPins() []schema.Pin {
	var pins []schema.Pin
	for _, p := range s.treePins() {
		if len(s.below) > 0 && p.Where != schema.RuntimeWhere {
			p.Where += " (" + p.file + ")"
		}
		pins = append(pins, p.Pin)
	}
	return pins
}

// byUmbrella is repos by the path of the umbrella that lists each, as paths from that one.
func (s *Setup) byUmbrella(repos []string) map[string][]string {
	out := map[string][]string{}
	for _, repo := range repos {
		u, child, _, ok := s.listing(repo)
		if !ok {
			child = repo // the run creates it, in the project itself
		}
		out[u.at] = append(out[u.at], child)
	}
	return out
}

// servicesOf are the services of a sandbox that holds the leaves at repos: what services.For gives those of each umbrella, from its own
// runtime realm.
func (s *Setup) servicesOf(repos []string) ([]gungnir.Service, error) {
	byUmbrella := s.byUmbrella(repos)
	var sets []services.Set
	for _, u := range s.umbrellas() {
		if len(byUmbrella[u.at]) == 0 {
			continue
		}
		list, err := services.For(u.node.Umbrella, byUmbrella[u.at], setupLoader{s, u})
		if err != nil {
			return nil, u.names(err)
		}
		of := "the project"
		if u.at != "" {
			of = u.at
		}
		sets = append(sets, services.Set{Of: of, List: list})
	}
	if len(sets) == 1 {
		return sets[0].List, nil
	}
	return services.Join(sets)
}

// names is err, which names repositories by their paths from u, with u named when it is not the project itself.
func (u umbrella) names(err error) error {
	if u.at == "" {
		return err
	}
	return &belowError{u.at, err}
}

type belowError struct {
	at  string
	err error
}

func (e *belowError) Error() string { return e.at + ": " + e.err.Error() }
func (e *belowError) Unwrap() error { return e.err }

// setupLoader is the services.Loader of an umbrella of a run: the realms the run loaded.
type setupLoader struct {
	s *Setup
	u umbrella
}

func (l setupLoader) Leaf(repo string) (*realm.Realm, error) { return l.s.RealmOf(l.u.from(repo)) }
func (l setupLoader) Runtime() (*realm.Realm, error)         { return l.s.runtimeOf(l.u), nil }
