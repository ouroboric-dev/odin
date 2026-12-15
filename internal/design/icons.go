package design

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
)

// The company's icons (change product-icons). tokens.json's icons names the set and its folder; the folder holds one
// SVG for each name of the list (schema.IconNames), and any added icon besides. A prototype names an icon, and Odin draws it from here:
// only its viewBox, its colour attributes and its shapes, so an icon file can bring no script, link or style into a
// page.

// Icon is an icon of the company's set, as a page draws it.
type Icon struct {
	ViewBox string // the icon's own
	Attrs   string // the colour and stroke attributes of its root, each as ` name="value"`, in the file's order
	Shapes  string // its shapes, written again with their geometry and colour attributes only
}

// iconShapes are the elements an icon draws with; iconDropped are the ones it may hold that draw nothing, left out.
var (
	iconShapes  = []string{"path", "circle", "ellipse", "rect", "line", "polyline", "polygon", "g"}
	iconDropped = []string{"title", "desc"}
	rootAttrs   = []string{"fill", "stroke", "stroke-width", "stroke-linecap", "stroke-linejoin", "fill-rule", "clip-rule"}
	shapeAttrs  = append([]string{"d", "cx", "cy", "r", "rx", "ry", "x", "y", "x1", "y1", "x2", "y2", "width", "height",
		"points", "transform", "opacity", "fill-opacity", "stroke-opacity", "stroke-miterlimit"}, rootAttrs...)
)

// iconFolder is the folder of the icon set tokens.json names, and whether it names one: icons is null or absent before
// the company chooses its set (step 6f).
func iconFolder(raw []byte) (string, bool, error) {
	var tokens struct {
		Icons *struct {
			Set   string `json:"set"`
			Files string `json:"files"`
		} `json:"icons"`
	}
	if err := json.Unmarshal(raw, &tokens); err != nil {
		return "", false, err
	}
	if tokens.Icons == nil {
		return "", false, nil
	}
	folder := path.Clean(tokens.Icons.Files)
	if tokens.Icons.Files == "" {
		folder = "icons"
	}
	return folder, true, nil
}

// iconProblems says what keeps the icon set tokens.json names from being drawn: a name of the list without its file,
// and a file that is not an icon.
func iconProblems(files map[string][]byte) []string {
	raw, ok := files["tokens.json"]
	if !ok {
		return nil
	}
	folder, set, err := iconFolder(raw)
	if err != nil || !set {
		return nil
	}
	var tokens struct {
		Icons struct {
			Set string `json:"set"`
		} `json:"icons"`
	}
	_ = json.Unmarshal(raw, &tokens)
	var problems []string
	for _, name := range schema.IconNames() {
		file := path.Join(folder, name+".svg")
		b, ok := files[file]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s is missing: tokens.json names an icon set (%s), which has every icon of the list", file, tokens.Icons.Set))
			continue
		}
		if _, err := parseIcon(b); err != nil {
			problems = append(problems, file+" "+err.Error())
		}
	}
	return problems
}

// referenceIcon is how the reference page shows an icon of the company's set by name, as Asgard writes its Icons
// section (brand tools spec §5.8) and the web realm's fidelity check reads it. Before the set, the page shows a drawn
// star in each variant instead.
var referenceIcon = regexp.MustCompile(`class="ds-icon" data-icon="([a-z0-9-]+)"`)

// referenceIconProblems says where the reference page and tokens.json disagree on the icon set (B-399): a set the page
// shows no icon of, or icons the page names with no set. Either way the reference is not the one Asgard writes for
// this tokens.json, and every icon a product draws would differ from it.
func referenceIconProblems(files map[string][]byte) []string {
	raw, ok := files["tokens.json"]
	page, hasPage := files["reference/playground.html"]
	if !ok || !hasPage {
		return nil
	}
	_, set, err := iconFolder(raw)
	if err != nil {
		return nil
	}
	var shown []string
	for _, m := range referenceIcon.FindAllStringSubmatch(string(page), -1) {
		if !slices.Contains(shown, m[1]) {
			shown = append(shown, m[1])
		}
	}
	switch {
	case set && len(shown) == 0:
		var tokens struct {
			Icons struct {
				Set string `json:"set"`
			} `json:"icons"`
		}
		_ = json.Unmarshal(raw, &tokens)
		return []string{fmt.Sprintf("reference/playground.html shows no icon by name, and tokens.json names an icon set (%s): "+
			"the reference was written before the set was chosen at Asgard's step 6f; write it again (brand.sh reference), "+
			"so that it shows the company's icons", tokens.Icons.Set)}
	case !set && len(shown) > 0:
		return []string{fmt.Sprintf("reference/playground.html shows icons by name (%s), and tokens.json names no icon set: "+
			"a set is chosen at Asgard's step 6f, which writes tokens.json's icons and the icons/ folder; choose it, or "+
			"write the reference again (brand.sh reference)", strings.Join(shown, ", "))}
	}
	return nil
}

// parseIcon reads an icon file: an svg with a viewBox, holding shapes only.
func parseIcon(b []byte) (Icon, error) {
	d := xml.NewDecoder(strings.NewReader(string(b)))
	d.Entity = xml.HTMLEntity
	var icon Icon
	var out strings.Builder
	depth, skip := 0, 0 // skip: how deep the element left out is, 0 when none
	for {
		t, err := d.Token()
		if errors.Is(err, io.EOF) {
			if icon.ViewBox == "" { // no svg root was read: an empty file, or text
				return Icon{}, errors.New("is not an SVG")
			}
			icon.Shapes = out.String()
			return icon, nil
		}
		if err != nil {
			return Icon{}, fmt.Errorf("is not well-formed: %v", err)
		}
		switch x := t.(type) {
		case xml.StartElement:
			depth++
			name := x.Name.Local
			if depth == 1 {
				if name != "svg" {
					return Icon{}, errors.New("is not an SVG")
				}
				for _, a := range x.Attr {
					switch {
					case a.Name.Space != "":
					case a.Name.Local == "viewBox":
						icon.ViewBox = a.Value
					case slices.Contains(rootAttrs, a.Name.Local) && safeValue(a.Value):
						icon.Attrs += " " + a.Name.Local + `="` + html.EscapeString(a.Value) + `"`
					}
				}
				if icon.ViewBox == "" {
					return Icon{}, errors.New("has no viewBox")
				}
				continue
			}
			if skip > 0 {
				continue
			}
			if slices.Contains(iconDropped, name) {
				skip = depth
				continue
			}
			if !slices.Contains(iconShapes, name) {
				return Icon{}, fmt.Errorf("holds <%s>, which is not a shape: an icon draws with %s", name, strings.Join(iconShapes, ", "))
			}
			out.WriteString("<" + name)
			for _, a := range x.Attr {
				if a.Name.Space == "" && slices.Contains(shapeAttrs, a.Name.Local) && safeValue(a.Value) {
					out.WriteString(" " + a.Name.Local + `="` + html.EscapeString(a.Value) + `"`)
				}
			}
			out.WriteString(">")
		case xml.EndElement:
			if depth > 1 && skip == 0 {
				out.WriteString("</" + x.Name.Local + ">")
			}
			if depth == skip {
				skip = 0
			}
			depth--
		}
	}
}

// safeValue reports whether an attribute's value draws with what the icon holds: no reference to another resource.
func safeValue(v string) bool {
	low := strings.ToLower(v)
	return !strings.Contains(low, "url(") && !strings.Contains(low, "javascript:")
}

// Icons lists the icons the company's set holds: the list's icons it holds, in the list's order, then added ones
// by name (B-470), or nil for a company that has not chosen its set. Load refuses a set that lacks a list icon.
func (in *Input) Icons() []string {
	folder, set, err := iconFolder(in.files["tokens.json"])
	if err != nil || !set {
		return nil
	}
	var out []string
	for _, name := range schema.IconNames() {
		if _, ok := in.files[path.Join(folder, name+".svg")]; ok {
			out = append(out, name)
		}
	}
	var added []string
	for file := range in.files {
		if path.Dir(file) == folder && strings.HasSuffix(file, ".svg") {
			if name := strings.TrimSuffix(path.Base(file), ".svg"); !slices.Contains(out, name) {
				added = append(added, name)
			}
		}
	}
	slices.Sort(added)
	return append(out, added...)
}

// Icon is the icon name of the company's set, as a page draws it, and whether the set has it.
func (in *Input) Icon(name string) (Icon, bool) {
	folder, set, err := iconFolder(in.files["tokens.json"])
	if err != nil || !set {
		return Icon{}, false
	}
	b, ok := in.files[path.Join(folder, name+".svg")]
	if !ok {
		return Icon{}, false
	}
	icon, err := parseIcon(b)
	return icon, err == nil
}
