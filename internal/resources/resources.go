// Package resources reads, checks and copies the operator's resource files: a folder whose resources.yaml lists
// each file with one line on what it is. The operator names the folder, so Load reads it whole, once, and
// everything after works on what it read.
package resources

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	manifestName = "resources.yaml"
	maxFiles     = 500
	maxBytes     = 32 << 20
)

// Entry is one listed file: its slash path in the folder and the one line on what it is.
type Entry struct{ Path, About string }

// Input is a folder of resource files that passed the checks.
type Input struct {
	SHA256   string // of every entry's path, about and bytes, in the order of resources.yaml
	manifest []byte
	entries  []Entry
	files    map[string][]byte
}

// Load reads the folder dir. The error names every problem found, one per line, each starting with "resources: ".
func Load(dir string) (*Input, error) {
	st, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("resources: %s: %w", dir, err)
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("resources: %s is not a folder", dir)
	}
	root, err := os.OpenRoot(dir) // no path below it leads outside, even through a link
	if err != nil {
		return nil, fmt.Errorf("resources: %s: %w", dir, err)
	}
	defer root.Close()
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, "resources: "+fmt.Sprintf(format, args...))
	}

	raw, readErr := fs.ReadFile(root.FS(), manifestName)
	var entries []Entry
	if readErr != nil {
		add("resources.yaml is missing")
	} else {
		var more []string
		entries, more = parse(raw)
		problems = append(problems, more...)
	}
	listed := map[string]bool{}
	for _, e := range entries {
		listed[e.Path] = true
	}

	found := map[string]bool{}
	count, total := 0, int64(0)
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		if slices.ContainsFunc(strings.Split(p, "/"), isGit) {
			add("%s is a git file", p)
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			add("%s is not a regular file", p)
			return nil
		}
		if p == manifestName {
			return nil
		}
		found[p] = true
		count++
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		if !listed[p] {
			add("%s is not listed in resources.yaml", p)
		}
		return nil
	})
	if err != nil {
		add("%s: %v", dir, err)
	}
	for _, e := range entries {
		if fs.ValidPath(e.Path) && path.Clean(e.Path) == e.Path && e.Path != manifestName && !found[e.Path] {
			add("%s is listed but missing", e.Path)
		}
	}
	if count > maxFiles {
		add("%d files, at most %d", count, maxFiles)
	}
	if total > maxBytes {
		add("%d bytes, at most 32 MiB", total)
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("%s", strings.Join(problems, "\n"))
	}

	in := &Input{manifest: raw, entries: entries, files: map[string][]byte{}}
	h := sha256.New()
	for _, e := range entries {
		b, err := fs.ReadFile(root.FS(), e.Path)
		if err != nil {
			return nil, fmt.Errorf("resources: %s: %w", e.Path, err)
		}
		in.files[e.Path] = b
		fmt.Fprintf(h, "%s\x00%s\x00%d\x00", e.Path, e.About, len(b))
		h.Write(b)
	}
	in.SHA256 = hex.EncodeToString(h.Sum(nil))
	return in, nil
}

func isGit(name string) bool {
	return name == ".git" || name == ".gitmodules" || name == ".gitattributes" || name == ".gitignore"
}

// parse reads resources.yaml: its entries and what is wrong with it.
func parse(raw []byte) ([]Entry, []string) {
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, "resources: "+fmt.Sprintf(format, args...))
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		add("resources.yaml is not valid YAML: %v", err)
		return nil, problems
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		add("resources.yaml is not valid YAML: it is not a mapping")
		return nil, problems
	}
	var list *yaml.Node
	m := doc.Content[0]
	for i := 0; i+1 < len(m.Content); i += 2 {
		if key := m.Content[i].Value; key != "files" {
			add("resources.yaml has the key %s; it has only files", key)
		} else {
			list = m.Content[i+1]
		}
	}
	if list == nil || list.Kind != yaml.SequenceNode || len(list.Content) == 0 {
		add("resources.yaml lists no files")
		return nil, problems
	}
	var entries []Entry
	seen := map[string]bool{}
	for i, n := range list.Content {
		num := i + 1
		if n.Kind != yaml.MappingNode {
			add("entry %d is not a mapping of path and about", num)
			continue
		}
		var p, about string
		var hasPath, hasAbout bool
		for j := 0; j+1 < len(n.Content); j += 2 {
			k, v := n.Content[j].Value, n.Content[j+1]
			text := ""
			if v.Kind == yaml.ScalarNode && v.Tag == "!!str" {
				text = v.Value
			}
			switch k {
			case "path":
				p, hasPath = text, text != ""
			case "about":
				about, hasAbout = text, text != ""
			default:
				add("entry %d has the key %s; an entry has only path and about", num, k)
			}
		}
		if !hasPath {
			add("entry %d has no path", num)
			continue
		}
		if !hasAbout {
			add("%s has no about", p)
		} else if strings.ContainsAny(about, "\r\n") {
			add("%s: about is one line", p)
		}
		switch {
		case p == manifestName:
			add("resources.yaml cannot list itself")
			continue
		case !fs.ValidPath(p) || path.Clean(p) != p || p == "." || strings.ContainsRune(p, '\\'):
			add("%s is not a path inside the folder", p)
			continue
		case seen[p]:
			add("%s is listed twice", p)
			continue
		}
		seen[p] = true
		entries = append(entries, Entry{Path: p, About: about})
	}
	return entries, problems
}

// Entries lists the listed files, in the order of resources.yaml.
func (in *Input) Entries() []Entry { return slices.Clone(in.entries) }

// File is the bytes of the listed file at the slash path p, or nil when none is listed there.
func (in *Input) File(p string) []byte { return bytes.Clone(in.files[p]) }

// Write makes the folder rel of root hold resources.yaml and the listed files. What was at rel goes first: a
// folder with its contents, or a link without what it points to.
func (in *Input) Write(root, rel string) error {
	dst := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0o750); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dst, manifestName), in.manifest, 0o600); err != nil {
		return err
	}
	for _, e := range in.entries {
		p := filepath.Join(dst, filepath.FromSlash(e.Path))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			return err
		}
		if err := os.WriteFile(p, in.files[e.Path], 0o600); err != nil {
			return err
		}
	}
	return nil
}
