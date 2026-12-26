// Package design reads, checks and copies a design input (spec §4.1): a folder in the shape of a company's
// identity, as the token contract (brand tools spec §5.5) and the reference (§5.8) define it. The operator names
// the folder, so Load reads it whole, once, and everything after works on what it read.
//
// The reference's stylesheet is the list of what a prototype is built from: the classes it styles, among them the
// layout classes, and the steps data-gap takes. Load refuses a stylesheet that lacks a layout class, with Gungnir's
// reason (schema.LayoutRefusal), so the operator learns it when the run starts and not from a screen session.
package design

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
)

// A design input is tokens, a few fonts, a logo and a reference. More than this is a folder that is not one.
const (
	MaxFiles = 500
	MaxBytes = 32 << 20
)

// Input is a design input that passed the checks.
type Input struct {
	SHA256 string // of every file's path and bytes, in path order
	files  map[string][]byte
	sheets []string // the further stylesheets the manifest lists
}

var (
	required    = []string{"tokens.json", "tokens.css", "fonts.css", "logo/logo.svg", "logo/logo-dark.svg", stylesheet, "reference/playground.html"}
	colours     = []string{"bg", "surface", "border", "text", "muted", "accent", "accent-text", "on-accent", "ok", "warn", "crit"}
	roles       = []string{"wordmark", "display", "heading", "body", "ui"}
	sections    = map[string][]string{"radius": {"sm", "md", "lg", "button"}, "elevation": {"card", "overlay"}, "motion": nil, "focus": nil, "components": {"button", "link", "card", "message", "nav", "image", "icons"}}
	hexColour   = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	cssURL      = regexp.MustCompile(`url\(\s*["']?([^"')]+)["']?\s*\)`)
	fontExts    = []string{".ttf", ".otf", ".woff", ".woff2"}
	licenceName = regexp.MustCompile(`(?i)^(OFL\.txt|UFL\.txt|licen[cs]e.*)$`)
)

// Load reads the design input in dir. It refuses a folder with anything but regular files and folders, and one
// that breaks the token contract; the error names every problem found.
func Load(dir string) (*Input, error) {
	files, err := read(dir)
	if err != nil {
		return nil, fmt.Errorf("the design input %s: %w", dir, err)
	}
	return FromFiles(dir, files)
}

// FromFiles is Load of files that were read already, by their slash path. The caller took regular files only, and held
// them to MaxFiles and MaxBytes. name says in an error which design input it is.
func FromFiles(name string, files map[string][]byte) (*Input, error) {
	for _, p := range slices.Sorted(maps.Keys(files)) {
		if slices.ContainsFunc(strings.Split(p, "/"), isGit) {
			return nil, fmt.Errorf("the design input %s: %w", name, gitFileError(p))
		}
	}
	if problems := check(files); len(problems) > 0 {
		return nil, fmt.Errorf("the design input %s fails the token contract:\n  %s", name, strings.Join(problems, "\n  "))
	}
	sheets, _ := manifest(files)
	h := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(h, "%s\x00%d\x00", name, len(files[name]))
		h.Write(files[name])
	}
	return &Input{SHA256: hex.EncodeToString(h.Sum(nil)), files: files, sheets: sheets}, nil
}

func isGit(name string) bool { return strings.HasPrefix(name, ".git") }

func gitFileError(p string) error {
	return fmt.Errorf("%s: a design input holds no git file, which would change what the copy commits", p)
}

// read returns every file of dir by its slash path.
func read(dir string) (map[string][]byte, error) {
	if st, err := os.Stat(dir); err != nil {
		return nil, err
	} else if !st.IsDir() {
		return nil, fmt.Errorf("it is not a folder")
	}
	root, err := os.OpenRoot(dir) // no path below it leads outside, even through a link
	if err != nil {
		return nil, err
	}
	defer root.Close()
	files, size := map[string][]byte{}, int64(0)
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == "." {
			return err
		}
		if isGit(d.Name()) {
			return gitFileError(p)
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file", p)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		size += info.Size()
		if len(files) == MaxFiles || size > MaxBytes {
			return fmt.Errorf("it holds more than %d files or %d bytes, so it is not an identity folder", MaxFiles, MaxBytes)
		}
		files[p], err = fs.ReadFile(root.FS(), p)
		return err
	})
	return files, err
}

// check lists what in files breaks the token contract.
func check(files map[string][]byte) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	for _, name := range required {
		if _, ok := files[name]; !ok {
			add("%s is missing", name)
		}
	}
	if css, ok := files["fonts.css"]; ok {
		for _, m := range cssURL.FindAllStringSubmatch(string(css), -1) {
			if _, ok := files[path.Clean(m[1])]; !ok {
				add("fonts.css names %s, which is not a file of the input", m[1])
			}
		}
	}
	// The stylesheet is the list of the layout classes: one written before them lays out no prototype.
	if css, ok := files[stylesheet]; ok {
		if why := schema.LayoutRefusal(Classes(css)); why != "" {
			add("%s", why)
		}
	}
	_, manifestProblems := manifest(files)
	problems = append(problems, manifestProblems...)
	problems = append(problems, iconProblems(files)...)
	problems = append(problems, referenceIconProblems(files)...)
	raw, ok := files["tokens.json"]
	if !ok {
		return problems
	}
	var tokens struct {
		Light, Dark map[string]any
		Type        struct {
			Fonts map[string]*struct {
				Family, Licence string
				Files           *string
			}
			Scale struct{ Sizes map[string]float64 }
		}
		Space, Breakpoints []float64
		Target             float64
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(raw, &tokens); err != nil {
		add("tokens.json: %v", err)
		return problems
	}
	if err := json.Unmarshal(raw, &all); err != nil {
		add("tokens.json: %v", err)
		return problems
	}
	css, hasCSS := files["tokens.css"]
	property := func(name string) {
		if hasCSS && !strings.Contains(string(css), name+":") {
			add("tokens.css does not set %s; generate it again from tokens.json", name)
		}
	}
	for _, mode := range []struct {
		name    string
		palette map[string]any
	}{{"light", tokens.Light}, {"dark", tokens.Dark}} {
		for _, c := range colours {
			if v, ok := mode.palette[c].(string); !ok || !hexColour.MatchString(v) {
				add("tokens.json: %s.%s is missing or not #RRGGBB", mode.name, c)
			}
		}
	}
	for _, c := range colours {
		property("--color-" + c)
	}
	for _, role := range roles {
		f := tokens.Type.Fonts[role]
		if f == nil || f.Family == "" {
			add("tokens.json: type.fonts.%s names no family", role)
			continue
		}
		property("--font-" + role)
		if f.Files == nil {
			continue // a font the product does not ship: the reader's device supplies it
		}
		folder := path.Clean(*f.Files)
		if !filepath.IsLocal(folder) {
			add("tokens.json: type.fonts.%s.files %q must be a folder inside the input", role, *f.Files)
			continue
		}
		var font, licence bool
		for name := range files {
			if path.Dir(name) == folder {
				font = font || slices.Contains(fontExts, strings.ToLower(path.Ext(name)))
				licence = licence || licenceName.MatchString(path.Base(name))
			}
		}
		if !font {
			add("%s holds no font file (type.fonts.%s)", folder, role)
		}
		if !licence || f.Licence == "" {
			add("%s holds no licence file, or type.fonts.%s names no licence", folder, role)
		}
	}
	for _, size := range []string{"small", "body", "h3", "h2", "h1", "display"} {
		if tokens.Type.Scale.Sizes[size] <= 0 {
			add("tokens.json: type.scale.sizes.%s is missing", size)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(sections)) {
		var section map[string]any
		if err := json.Unmarshal(all[name], &section); err != nil || len(section) == 0 {
			add("tokens.json: %s is missing", name)
			continue
		}
		for _, key := range sections[name] {
			if section[key] == nil {
				add("tokens.json: %s.%s is missing", name, key)
			}
		}
	}
	if len(tokens.Space) == 0 {
		add("tokens.json: space is missing")
	}
	if len(tokens.Breakpoints) == 0 {
		add("tokens.json: breakpoints is missing")
	}
	if tokens.Target <= 0 {
		add("tokens.json: target is missing")
	}
	return problems
}

// File is the bytes of the input's file at the slash path name, and whether the input holds it.
func (in *Input) File(name string) ([]byte, bool) {
	b, ok := in.files[name]
	return bytes.Clone(b), ok
}

// stylesheet is the reference's stylesheet, which lists what a prototype may use (brand tools spec §5.5).
const stylesheet = "reference/components.css"

var (
	cssComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	cssClass   = regexp.MustCompile(`\.([A-Za-z_][A-Za-z0-9_-]*)`)
)

// Classes lists the classes that css, the text of a reference's components.css, styles, in order, each once.
func Classes(css []byte) []string {
	var out []string
	for _, m := range cssClass.FindAllStringSubmatch(cssComment.ReplaceAllString(string(css), ""), -1) {
		out = append(out, m[1])
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Classes lists the classes the reference's components.css and the further stylesheets style: the only ones a
// prototype may use.
func (in *Input) Classes() []string {
	out := Classes(in.files[stylesheet])
	for _, sheet := range in.sheets {
		out = append(out, Classes(in.files[sheet])...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Stylesheets lists the further stylesheets the manifest names, in its order, each once; reference/components.css,
// the base, is not one.
func (in *Input) Stylesheets() []string { return slices.Clone(in.sheets) }

// GapSteps lists the steps data-gap takes: the stylesheet holds one [data-gap="N"] rule for each step of the company's
// spacing scale, and no other file lists them.
func (in *Input) GapSteps() []string { return schema.GapSteps(string(in.files[stylesheet])) }

// PrimaryButton is the button variant the company chose (tokens.json, components.button), or "" when the input names
// none: a value that is no text. Every other button of the company is outlined (brand tools spec §5.5).
func (in *Input) PrimaryButton() string {
	var tokens struct {
		Components map[string]any `json:"components"`
	}
	if err := json.Unmarshal(in.files["tokens.json"], &tokens); err != nil {
		return ""
	}
	variant, _ := tokens.Components["button"].(string)
	return variant
}

// Target is the target height of the design system in pixels (tokens.json, target): how high a button or a field is
// at least. Load refuses an input that sets none, so there is no other number to fall back on.
func (in *Input) Target() float64 {
	var tokens struct {
		Target float64 `json:"target"`
	}
	if err := json.Unmarshal(in.files["tokens.json"], &tokens); err != nil {
		return 0
	}
	return tokens.Target
}

// Files lists the slash paths of the input's files, in order.
func (in *Input) Files() []string { return slices.Sorted(maps.Keys(in.files)) }

// FontFiles lists the files fonts.css loads, in order, each once.
func (in *Input) FontFiles() []string {
	var out []string
	for _, m := range cssURL.FindAllStringSubmatch(string(in.files["fonts.css"]), -1) {
		out = append(out, path.Clean(m[1]))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Write makes the folder rel of root hold exactly the input's files. What was at rel goes first: a folder with
// its contents, or a link without what it points to.
func (in *Input) Write(root, rel string) error {
	dst := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	for name, b := range in.files {
		p := filepath.Join(dst, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			return err
		}
	}
	return nil
}
