// Package private finds the names of a project's private repositories in a text that others will read.
package private

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
)

// Names are the private repositories of a project's tree, and what each is called.
type Names struct {
	Public       bool // the project itself is public, and so is what is committed in it
	repositories []repository
	called       []string // what the project is called, as a path to its folder ends
}

type repository struct {
	path  string   // from the project, "." for the project itself
	child bool     // the project's own umbrella.yaml and .gitmodules name it
	from  string   // its path as a text gives it, "" for none and for one that is no more than a name with another meaning
	words []string // owner/name, and each name that is no everyday word, in lower case
}

// everyday are names that a repository often has and that a text has for other reasons. Such a name counts with its owner or as a path, and so does
// one with a dot, which can be a folder that many repositories have, or a site.
var everyday = strings.Fields(`admin android api app application apps assets auth backend blog book books build cli client cloud common company config
	console core dashboard data database db deploy design desktop dev docs documentation engine events example examples frontend gateway home images
	infra infrastructure internal ios jobs landing lib library libs main mobile models monitoring node notes ops packages payments platform plugin
	plugins portal private product products project projects proxy public registry report reports repo repos schema schemas scripts sdk search
	server service services shared shop site store storage studio template templates test tests tool tooling tools types ui users util utils web website
	worker workers`)

// escaped is a sign that Markdown escapes, such as the line in a_name.
var escaped = regexp.MustCompile(`\\([[:punct:]])`)

// Of reads the names of the project at dir from its umbrella.yaml and .gitmodules, and from those of the umbrellas below it. An umbrella
// below that is not checked out or can't be read is private. A folder with no umbrella.yaml has no names. folders are others that the project is in,
// "" for none: a run works in a copy, and a text can have a path to the operator's.
func Of(ctx context.Context, dir string, folders ...string) (*Names, error) {
	u, err := schema.LoadUmbrella(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return &Names{}, nil
	} else if err != nil {
		return nil, fmt.Errorf("the names of the private repositories: %w", err)
	}
	n := &Names{Public: u.Visibility == gungnir.VisibilityPublic}
	origin, err := config(ctx, dir, "remote.origin.url")
	if err != nil {
		return nil, err
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return nil, err
	}
	n.called = []string{lastOf(origin), lastOf(dir)}
	for _, folder := range folders {
		n.called = append(n.called, lastOf(folder))
	}
	slices.Sort(n.called)
	n.called = slices.DeleteFunc(slices.Compact(n.called), func(name string) bool { return name == "" })
	open := map[string]bool{} // what the public repositories are called
	n.add(open, repository{path: "."}, n.Public, u.Owner, origin)
	if err := n.below(ctx, open, dir, "", u); err != nil {
		return nil, err
	}
	for i, r := range n.repositories {
		n.repositories[i].words = slices.DeleteFunc(r.words, func(w string) bool { return open[w] })
	}
	return n, nil
}

// below adds the repositories that the umbrella u in dir lists. at is its path from the project.
func (n *Names) below(ctx context.Context, open map[string]bool, dir, at string, u *schema.Umbrella) error {
	names, addresses, err := submodules(ctx, dir)
	if err != nil {
		return err
	}
	for _, p := range u.Paths() {
		c, here := u.Children[p], path.Join(at, p)
		sub, public := childOf(dir, p, c)
		more := []string{addresses[p]}
		if name := names[p]; name != p { // git gives the path as the name when nobody chooses one
			more = append(more, name)
		}
		r := repository{path: here, child: at == "", from: strings.ToLower(here)}
		for _, project := range n.called {
			r.words = append(r.words, project+"/"+r.from)
		}
		if !strings.Contains(r.from, "/") && !telling(r.from) {
			if r.from += "/"; strings.Contains(r.from, ".") {
				r.from = ""
			}
		}
		n.add(open, r, public, c.Owner, more...)
		if sub != nil {
			if err := n.below(ctx, open, filepath.Join(dir, p), here, sub); err != nil {
				return err
			}
		}
	}
	return nil
}

// childOf says whether the child c at p of the umbrella in dir is public, and gives its own umbrella.yaml when it is an umbrella
// that can be read.
func childOf(dir, p string, c schema.Child) (sub *schema.Umbrella, public bool) {
	public = c.Visibility == gungnir.VisibilityPublic
	if c.Kind != schema.ChildUmbrella {
		return nil, public
	}
	sub, err := schema.LoadUmbrella(filepath.Join(dir, p))
	if err != nil {
		return nil, false
	}
	return sub, public && sub.Visibility == gungnir.VisibilityPublic
}

// Public are the public repositories of paths in the project at dir, "." for the project itself. It reads the umbrella.yaml files alone.
func Public(dir string, paths []string) ([]string, error) {
	u, err := schema.LoadUmbrella(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("who can read the repositories: %w", err)
	}
	var out []string
	keep := func(at string) {
		if slices.Contains(paths, at) {
			out = append(out, at)
		}
	}
	if u.Visibility == gungnir.VisibilityPublic {
		keep(".")
	}
	var below func(dir, at string, u *schema.Umbrella)
	below = func(dir, at string, u *schema.Umbrella) {
		for _, p := range u.Paths() {
			sub, public := childOf(dir, p, u.Children[p])
			if public {
				keep(path.Join(at, p))
			}
			if sub != nil {
				below(filepath.Join(dir, p), path.Join(at, p), sub)
			}
		}
	}
	below(dir, "", u)
	return out, nil
}

// add keeps what the repository r is called: its address and more of its names.
func (n *Names) add(open map[string]bool, r repository, public bool, owner string, called ...string) {
	for i, c := range called {
		c = strings.ToLower(strings.TrimSuffix(strings.TrimRight(c, "/"), ".git"))
		parts := strings.FieldsFunc(c, func(c rune) bool { return c == '/' || c == ':' })
		if len(parts) == 0 {
			continue
		}
		name := parts[len(parts)-1]
		if i == 0 {
			r.words = append(r.words, strings.ToLower(owner)+"/"+name)
			if len(parts) > 1 && !strings.HasPrefix(parts[len(parts)-2], ".") {
				r.words = append(r.words, parts[len(parts)-2]+"/"+name)
			}
		}
		if telling(name) {
			r.words = append(r.words, name)
		}
	}
	if !public {
		n.repositories = append(n.repositories, r)
		return
	}
	for _, w := range r.words {
		open[w] = true
	}
}

// telling says whether name alone, in lower case, means the repository.
func telling(name string) bool {
	return !slices.Contains(everyday, name) && !strings.Contains(name, ".") && utf8.RuneCountInString(name) > 2
}

// lastOf is the last name of address, which can be a folder, in lower case, "" for none.
func lastOf(address string) string {
	address = strings.ToLower(strings.TrimSuffix(strings.TrimRight(address, "/"), ".git"))
	return address[strings.LastIndexAny(address, "/:")+1:]
}

// Any says whether anything of the project is private.
func (n *Names) Any() bool { return len(n.repositories) > 0 }

// Say is what a person is told of files that go into a public repository, each given as a person reads it, and name the private
// repositories of names, as In gives them: a sentence without its full stop.
func Say(files string, several bool, names []string) string {
	return files + map[bool]string{false: " goes into a public repository and names ", true: " go into a public repository and name "}[several] + Named(names)
}

// Beware is what a person is told of a file that only they can put into a public repository, when it names the private repositories
// of names, as In gives them.
func Beware(file string, names []string) string {
	return file + " names " + Named(names) + ". Once it is in a public repository, everybody can read that."
}

// Split parts names, as In gives them: listed are those that the project's own umbrella.yaml and .gitmodules show to who reads the project,
// others are the rest.
func (n *Names) Split(names []string) (listed, others []string) {
	for _, p := range names {
		if slices.ContainsFunc(n.repositories, func(r repository) bool { return r.path == p && r.child }) {
			listed = append(listed, p)
		} else {
			others = append(others, p)
		}
	}
	return listed, others
}

// Listed is the short line on names that the project lists, for a reader who needs to do nothing. files begins it, such as "a.md names".
func Listed(files string, listed []string) string {
	it := "it"
	if len(listed) > 1 {
		it = "them"
	}
	said := make([]string, len(listed))
	for i, p := range listed {
		said[i] = fmt.Sprintf("%q", p)
	}
	return files + " " + strings.Join(said, ", ") + ". This repository lists " + it + " already."
}

// Named are the repositories of names, as In gives them, and that they are private.
func Named(names []string) string {
	said := make([]string, len(names))
	for i, p := range names {
		if said[i] = fmt.Sprintf("%q", p); p == "." {
			said[i] = "the project itself"
		}
	}
	if len(said) == 1 {
		return said[0] + ", which is private"
	}
	return strings.Join(said, ", ") + ", which are private"
}

// In are the paths of the private repositories that the text of file names, sorted, "." for the project itself. A name counts as a whole
// word, whatever its letter case.
func (n *Names) In(file string, text []byte) []string {
	if !n.Any() {
		return nil
	}
	s := string(text)
	if path.Ext(file) == ".json" {
		var v any
		if json.Unmarshal(text, &v) == nil {
			var b strings.Builder
			words(&b, v)
			s = b.String()
		}
	}
	s = strings.ToLower(escaped.ReplaceAllString(s, "$1"))
	var out []string
	for _, r := range n.repositories {
		if r.from != "" && has(s, r.from, true) || slices.ContainsFunc(r.words, func(w string) bool { return has(s, w, false) }) {
			out = append(out, r.path)
		}
	}
	slices.Sort(out)
	return out
}

// words writes each text in the JSON value v on lines of its own, as it reads without escapes.
func words(b *strings.Builder, v any) {
	switch v := v.(type) {
	case string:
		b.WriteString(v + "\n")
	case []any:
		for _, e := range v {
			words(b, e)
		}
	case map[string]any:
		for k, e := range v {
			b.WriteString(k + "\n")
			words(b, e)
		}
	}
}

// has reports whether text has word as a whole word, which the lines of Markdown's emphasis can stand around. A path from the project is none when it
// is the end of a longer path.
func has(text, word string, isPath bool) bool {
	for from := 0; ; {
		i := strings.Index(text[from:], word)
		if i < 0 {
			return false
		}
		i += from
		before, _ := utf8.DecodeLastRuneInString(strings.TrimRight(text[:i], "_"))
		after, _ := utf8.DecodeRuneInString(strings.TrimLeft(text[i+len(word):], "_"))
		longer := isPath && before == '/' && !strings.HasSuffix(text[:i], "./")
		if !joins(before) && (!joins(after) || strings.HasSuffix(word, "/")) && !longer {
			return true
		}
		from = i + len(word)
	}
}

func joins(r rune) bool {
	return r == '-' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// submodules are the names and the addresses in the .gitmodules of dir, by path.
func submodules(ctx context.Context, dir string) (names, addresses map[string]string, err error) {
	names, addresses = map[string]string{}, map[string]string{}
	file := filepath.Join(dir, ".gitmodules")
	if _, err := os.Lstat(file); errors.Is(err, fs.ErrNotExist) {
		return names, addresses, nil
	}
	out, err := git.Run(ctx, dir, "config", "-f", ".gitmodules", "-z", "--list")
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", file, err)
	}
	paths, urls := map[string]string{}, map[string]string{} // by name
	for _, entry := range strings.Split(out, "\x00") {
		key, value, _ := strings.Cut(entry, "\n")
		if name, ok := strings.CutPrefix(key, "submodule."); ok {
			if of, ok := strings.CutSuffix(name, ".path"); ok {
				paths[of] = value
			} else if of, ok := strings.CutSuffix(name, ".url"); ok {
				urls[of] = value
			}
		}
	}
	for name, p := range paths {
		names[p], addresses[p] = name, urls[name]
	}
	return names, addresses, nil
}

// config is a value of the git config of the repository in dir, "" for none.
func config(ctx context.Context, dir, key string) (string, error) {
	out, err := git.Run(ctx, dir, "config", "--local", "--get", key)
	if err != nil && !strings.Contains(err.Error(), "exit status 1") { // exit 1: it has none
		return "", err
	}
	return out, nil
}
