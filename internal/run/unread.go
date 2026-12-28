package run

import (
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"unicode"
)

// differing names the files that differ between t and now, without those that no run reads. When it is empty, a new run takes the same.
func (t taken) differing(now taken) []string {
	all := maps.Clone(t.files)
	maps.Copy(all, now.files)
	maps.DeleteFunc(all, func(p, _ string) bool { return t.files[p] == now.files[p] })
	was, is := t.uses(), now.uses()
	maps.DeleteFunc(all, func(p, _ string) bool { return was.notRead(p) && is.notRead(p) })
	return slices.Sorted(maps.Keys(all))
}

// used is what a run reads of a pack: the folders with what pack.yaml or the graph has it read, and more, files and folders that these
// name or that a file in the folders leads to.
type used struct{ folders, more []string }

// ownLayer names the layer above a realm. The checks of the realm's repository read it.
const ownLayer = ".ygg/guardrails/hierarchy.yaml"

// notRead says whether p is a realm's own file, which no run reads (TestARunTakesNothingFromARealmsOwnFiles): one at its top, in docs/
// or in .github/, or ownLayer, that is not used in some way. .gitattributes is none: by it git writes the files that an image is made from. A pack that has something at its top has no such file, nor has a folder that nobody listed.
func (u used) notRead(p string) bool {
	if top, _, deep := strings.Cut(p, "/"); p == "pack.yaml" || p == ".gitattributes" || deep && top != "docs" && top != ".github" && p != ownLayer {
		return false
	}
	in := func(at string) bool { return at == "." || p == at || strings.HasPrefix(p, at+"/") }
	return !slices.ContainsFunc(u.folders, in) && !slices.ContainsFunc(u.more, in)
}

func (t taken) uses() used {
	var u used
	folder := func(at string) {
		if at != "" {
			u.folders = append(u.folders, path.Clean(at))
		}
	}
	file := func(p string) {
		if p != "" {
			folder(path.Dir(p))
		}
	}
	for _, at := range t.templates() {
		folder(at)
	}
	if s := t.pack.Sandbox; s != nil {
		folder(s.Build)
		if s.Acceptance != nil {
			folder(s.Acceptance.Build)
		}
	}
	if s := t.pack.Scenarios; s != nil {
		file(s.Steps)
	}
	file(t.pack.Graph)
	for _, p := range t.prompts() {
		file(p)
	}
	// Any word that is a path counts, so that a field which gungnir adds does too.
	eachText(reflect.ValueOf(t.pack), func(text string) { u.more = append(u.more, paths(text)...) })
	eachText(reflect.ValueOf(t.graph), func(text string) { u.more = append(u.more, paths(text)...) })
	u.more = slices.DeleteFunc(u.more, func(p string) bool { return p == "." }) // a command's own folder, which is no folder of the pack
	// A file of those folders can lead out of them, as a COPY, an include or an extends does: any path with a .. in it counts.
	for p := range t.files {
		if !slices.ContainsFunc(u.folders, func(at string) bool { return at == "." || strings.HasPrefix(p, at+"/") }) {
			continue
		}
		text, err := os.ReadFile(filepath.Join(t.dir, filepath.FromSlash(p)))
		if err != nil {
			return used{folders: []string{"."}} // nobody can tell where it leads
		}
		for _, word := range words(string(text)) {
			// What the word starts with can stand for any folder, as $HERE does, so each of its ends counts, up to the last ..
			for parts := strings.Split(word, "/"); slices.Contains(parts, ".."); parts = parts[1:] {
				u.more = append(u.more, path.Join(path.Dir(p), path.Join(parts...)))
			}
		}
	}
	return u
}

// words are those of a text that can be paths.
func words(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("._-/", r)
	})
}

// paths are the words of a text, cleaned.
func paths(text string) []string {
	out := words(text)
	for i := range out {
		out[i] = path.Clean(out[i])
	}
	return out
}

// eachText gives visit every text in v.
func eachText(v reflect.Value, visit func(string)) {
	switch v.Kind() {
	case reflect.String:
		visit(v.String())
	case reflect.Pointer:
		if !v.IsNil() {
			eachText(v.Elem(), visit)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			eachText(v.Field(i), visit)
		}
	case reflect.Slice:
		for i := range v.Len() {
			eachText(v.Index(i), visit)
		}
	case reflect.Map:
		for _, k := range v.MapKeys() {
			eachText(k, visit)
			eachText(v.MapIndex(k), visit)
		}
	}
}
