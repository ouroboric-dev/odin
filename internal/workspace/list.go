package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/ouroboric-dev/gungnir/schema"
	"go.yaml.in/yaml/v3"
)

// ErrUnknown is what Lookup and Remove return for a name the list does not hold.
var ErrUnknown = errors.New("no such workspace")

// Entry is one workspace: its name and the absolute folder of its runs and config.
type Entry struct{ Name, Dir string }

// List is the file workspaces.yaml of a config folder.
type List struct{ path string }

// OpenList returns the list of the config folder. It reads nothing until a method is called.
func OpenList(configDir string) *List {
	return &List{path: filepath.Join(configDir, "workspaces.yaml")}
}

type listFile struct {
	Workspaces []listEntry `yaml:"workspaces"`
}

type listEntry struct {
	Name string `yaml:"name"`
	Dir  string `yaml:"dir"`
}

// All returns the entries sorted by name. A missing file is an empty list; an unknown key, an invalid or repeated
// name or a relative dir refuses the whole file.
func (l *List) All() ([]Entry, error) {
	data, err := os.ReadFile(l.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f listFile
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: %w", l.path, err)
	}
	seen := map[string]bool{}
	out := make([]Entry, 0, len(f.Workspaces))
	for _, e := range f.Workspaces {
		if err := check(e.Name, e.Dir); err != nil {
			return nil, fmt.Errorf("%s: %w", l.path, err)
		}
		if seen[e.Name] {
			return nil, fmt.Errorf("%s: workspace %q is listed twice", l.path, e.Name)
		}
		seen[e.Name] = true
		out = append(out, Entry(e))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// check is the rule of an entry as the list is read: a name of schema.ValidWorkspace and an absolute dir. It takes the
// reserved word unassigned, which only Add refuses: a list written by hand or before the word was reserved still
// reads, so ygg dashboard workspace remove can repair it.
func check(name, dir string) error {
	if !schema.ValidWorkspace(name) {
		return fmt.Errorf("%q is not a workspace name: lower case letters, digits and -, starting with a letter, 32 characters at most, and never a or api", name)
	}
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("the folder %q of workspace %q is not an absolute path", dir, name)
	}
	return nil
}

// Add appends an entry. An invalid, reserved or taken name or a relative dir is an error, and nothing is written.
func (l *List) Add(name, dir string) error {
	if err := CheckName(name); err != nil {
		return err
	}
	if err := check(name, dir); err != nil {
		return err
	}
	all, err := l.All()
	if err != nil {
		return err
	}
	for _, e := range all {
		if e.Name == name {
			return fmt.Errorf("workspace %q is already in the list (folder %s)", name, e.Dir)
		}
	}
	return l.write(append(all, Entry{Name: name, Dir: filepath.Clean(dir)}))
}

// Remove drops an entry. An unknown name is an error wrapping ErrUnknown.
func (l *List) Remove(name string) error {
	all, err := l.All()
	if err != nil {
		return err
	}
	kept := make([]Entry, 0, len(all))
	for _, e := range all {
		if e.Name != name {
			kept = append(kept, e)
		}
	}
	if len(kept) == len(all) {
		return fmt.Errorf("%w: %q", ErrUnknown, name)
	}
	return l.write(kept)
}

// Lookup returns the entry of a name, or an error wrapping ErrUnknown.
func (l *List) Lookup(name string) (Entry, error) {
	all, err := l.All()
	if err != nil {
		return Entry{}, err
	}
	for _, e := range all {
		if e.Name == name {
			return e, nil
		}
	}
	return Entry{}, fmt.Errorf("%w: %q", ErrUnknown, name)
}

func (l *List) write(entries []Entry) error {
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	f := listFile{Workspaces: make([]listEntry, 0, len(entries))}
	for _, e := range entries {
		f.Workspaces = append(f.Workspaces, listEntry(e))
	}
	data, err := yaml.Marshal(f)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Dir(l.path), filepath.Base(l.path), data, 0o600)
}
