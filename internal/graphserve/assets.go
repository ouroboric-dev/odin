// Package graphserve serves the graph editor's page: its files, embedded, and the routes that use them.
package graphserve

import (
	"embed"
	"io"
	"io/fs"
	"slices"
	"strings"
)

//go:embed page runpage
var pageFS embed.FS

// Assets are the page's files, by the name the a/ route serves them under (page.html is not one of them).
func Assets() fs.FS {
	sub, err := fs.Sub(pageFS, "page")
	if err != nil {
		panic(err) // the folder is embedded above
	}
	return hide(sub, "page.html")
}

// hide is fsys without the file called name in its root: it cannot be opened, read, statted, listed or found.
func hide(fsys fs.FS, name string) fs.FS { return hidden{fsys, name} }

type hidden struct {
	fs.FS
	name string
}

func (h hidden) Open(name string) (fs.File, error) {
	switch name {
	case h.name:
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	case ".":
		entries, err := fs.ReadDir(h.FS, ".")
		if err != nil {
			return nil, err
		}
		f, err := h.FS.Open(".")
		if err != nil {
			return nil, err
		}
		return &root{File: f, entries: slices.DeleteFunc(entries, func(e fs.DirEntry) bool { return e.Name() == h.name })}, nil
	}
	return h.FS.Open(name)
}

// root is the root folder, listing only the entries it was given.
type root struct {
	fs.File
	entries []fs.DirEntry
}

func (r *root) ReadDir(n int) ([]fs.DirEntry, error) {
	if n <= 0 {
		out := r.entries
		r.entries = nil
		return out, nil
	}
	if len(r.entries) == 0 {
		return nil, io.EOF
	}
	n = min(n, len(r.entries))
	out := r.entries[:n]
	r.entries = r.entries[n:]
	return out, nil
}

// RunPageAssets are the files of the new run view (runpage/), by the name the a/ route serves them under; its page.html
// is not one of them. They are joined by the layout of the map, page/layout.js, which both pages use: one file, so the
// two maps never place a box differently.
func RunPageAssets() fs.FS {
	sub, err := fs.Sub(pageFS, "runpage")
	if err != nil {
		panic(err) // the folder is embedded above
	}
	return hide(shared{sub}, "page.html")
}

// sharedFiles are the old page's files that the new page serves too, by their name in its root.
var sharedFiles = map[string]string{"layout.js": "page/layout.js"}

// shared is a folder with the shared files added to its root.
type shared struct{ fs.FS }

func (s shared) Open(name string) (fs.File, error) {
	if from, ok := sharedFiles[name]; ok {
		return pageFS.Open(from)
	}
	if name != "." {
		return s.FS.Open(name)
	}
	entries, err := fs.ReadDir(s.FS, ".")
	if err != nil {
		return nil, err
	}
	for name, from := range sharedFiles {
		e, err := fs.Stat(pageFS, from)
		if err != nil {
			return nil, err
		}
		entries = append(entries, fs.FileInfoToDirEntry(namedInfo{e, name}))
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	f, err := s.FS.Open(".")
	if err != nil {
		return nil, err
	}
	return &root{File: f, entries: entries}, nil
}

// namedInfo is a file's info under another name.
type namedInfo struct {
	fs.FileInfo
	name string
}

func (n namedInfo) Name() string { return n.name }
