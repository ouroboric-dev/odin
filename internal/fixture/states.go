package fixture

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// statesDir is the folder of a fixture that holds what its states add to the template's run.
const statesDir = "states"

// readStates reads what each state adds: its adds file, and its folder of files.
func (t *Template) readStates() error {
	for _, name := range names(t.States) {
		st := t.States[name]
		if st.Adds != "" {
			if err := t.readAdds(&st); err != nil {
				return err
			}
		}
		if err := t.readStateFiles(name, &st); err != nil {
			return err
		}
		t.States[name] = st
	}
	return nil
}

// readAdds reads the state's adds file: an optional first line {"run": {...}}, a merge patch of run.json, then ledger
// lines in the template's form. Each line is at or after the template's last line, and none after the file's last:
// the state's last line is the run's last. run.json with the merge must be a run.json of the fixture's run.
func (t *Template) readAdds(st *State) error {
	p := filepath.Join(t.Dir, statesDir, st.Adds)
	data, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	text := string(data)
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("%s is empty; an adds file holds a run line, ledger lines, or both", p)
	}
	first, rest, _ := strings.Cut(text, "\n")
	line := 1
	var head map[string]json.RawMessage
	if json.Unmarshal([]byte(first), &head) == nil && head["run"] != nil {
		if len(head) != 1 {
			return fmt.Errorf(`%s:1: the run line holds only "run"`, p)
		}
		if err := t.checkText(p+":1", first); err != nil {
			return err
		}
		if st.runData, err = t.mergeRun(head["run"]); err != nil {
			return fmt.Errorf("%s:1: %w", p, err)
		}
		if err := t.checkRunText(p+":1: the merge into "+path.Dir(t.runRel()), st.runData); err != nil {
			return err
		}
		text, line = rest, 2
	}
	if st.events, err = t.parseEvents(p, line, text); err != nil {
		return err
	}
	if len(st.events) == 0 {
		return nil
	}
	base := t.events[len(t.events)-1].offset
	last := st.events[len(st.events)-1].offset
	for i, e := range st.events {
		switch {
		case e.offset < base:
			return fmt.Errorf("%s:%d: the line comes before the template's last line, at %s; a state's lines come after it", p, line+i, base)
		case e.offset > last:
			return fmt.Errorf("%s:%d: the line comes after the last one, which the generator puts at now minus since", p, line+i)
		}
	}
	return nil
}

// mergeRun is the template's run.json with patch merged into it (RFC 7386: an object merges into an object, null
// removes a field, anything else replaces it), indented. Numbers keep their text.
func (t *Template) mergeRun(patch json.RawMessage) ([]byte, error) {
	var p any
	if err := decodeNumbers(patch, &p); err != nil {
		return nil, err
	}
	if _, ok := p.(map[string]any); !ok {
		return nil, errors.New(`"run" is not an object`)
	}
	var base any
	if err := decodeNumbers(t.fileOf(t.runRel()).data, &base); err != nil {
		return nil, fmt.Errorf("template/%s: %w", t.runRel(), err)
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(mergePatch(base, p)); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// decodeNumbers decodes data into v, each number a json.Number.
func decodeNumbers(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(v)
}

// mergePatch applies the merge patch p to doc, as RFC 7386 says.
func mergePatch(doc, p any) any {
	pm, ok := p.(map[string]any)
	if !ok {
		return p
	}
	dm, ok := doc.(map[string]any)
	if !ok {
		dm = map[string]any{}
	}
	for k, v := range pm {
		if v == nil {
			delete(dm, k)
			continue
		}
		dm[k] = mergePatch(dm[k], v)
	}
	return dm
}

// readStateFiles reads states/<name>/files/, when there is one: files laid out as in template/, which the state adds to
// the output. Each is new: a file the template has, git.yaml, the ledger, run.json and visit.json are refused, and
// so are a symlink, anything that is not a file or a folder, a name with @@ in it, and a .git.
func (t *Template) readStateFiles(name string, st *State) error {
	root := filepath.Join(t.Dir, statesDir, name, "files")
	if _, err := os.Lstat(root); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil || rel == "." {
			return err
		}
		rel = filepath.ToSlash(rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.Name() == ".git" || strings.Contains(d.Name(), "@@"):
			return fmt.Errorf("%s: a state's file is not named .git, and has no @@ in its name", p)
		case info.IsDir():
			st.files = append(st.files, file{rel: rel, dir: true})
			return nil
		case !info.Mode().IsRegular():
			return fmt.Errorf("%s is not a file or a folder; a state's files are only those", p)
		case rel == visitFile:
			return fmt.Errorf("%s: the generator writes %s, the operator's last look; a state's files hold none", p, visitFile)
		case rel == gitFile || rel == t.ledgerRel() || rel == t.runRel() || t.fileOf(rel) != nil:
			return fmt.Errorf("%s: the template has template/%s; a state's files only add, and its run changes go in its adds file", p, rel)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		f := file{rel: rel, exec: info.Mode()&0o111 != 0, data: data, text: utf8.Valid(data) && !bytes.Contains(data, []byte{0})}
		if f.text {
			if err := t.checkText(p, string(data)); err != nil {
				return err
			}
		}
		st.files = append(st.files, f)
		return nil
	})
}

// filesOf is the files the state's output holds: the template's, run.json with the state's merge, and the state's
// own after them.
func (t *Template) filesOf(st State) []file {
	if st.runData == nil && len(st.files) == 0 {
		return t.files
	}
	files := make([]file, 0, len(t.files)+len(st.files))
	for _, f := range t.files {
		if f.rel == t.runRel() && st.runData != nil {
			f.data = st.runData
		}
		files = append(files, f)
	}
	return append(files, st.files...)
}

// eventsOf is the run's ledger lines in the state: the template's, then the state's.
func (t *Template) eventsOf(st State) []event {
	if len(st.events) == 0 {
		return t.events
	}
	return append(append([]event(nil), t.events...), st.events...)
}
