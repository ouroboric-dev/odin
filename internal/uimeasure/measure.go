package uimeasure

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The bounds of a measure.json. A sandbox writes it from a session's markup, so nothing in it is trusted.
const (
	MaxBytes    = 4 << 20 // the most bytes of the file
	MaxFindings = 1000    // the most findings of one draw

	maxBrowser = 100  // the most bytes of the browser's name
	maxTarget  = 512  // the most bytes of a draw's target
	maxKey     = 4096 // the most bytes of a finding's key
	maxElement = 2048 // the most bytes of a finding's element
	maxWhat    = 4096 // the most bytes of a finding's words
)

// Finding is one fault the function found in one draw, as the function returns it.
type Finding struct {
	Rule    string  `json:"rule"`    // one of the rendered rules
	Key     string  `json:"key"`     // the rule, then the place of each element it names in the document
	Element string  `json:"element"` // the elements' names: the tag, the classes and the first words of each
	What    string  `json:"what"`    // the fault in words, with what was measured
	Value   float64 `json:"value"`   // what was measured
}

// Draw is one page drawn in one mode at one width, and what the function found in it.
type Draw struct {
	Name     string // <screen>.<state or _>.<mode>.<width>.png, as the capture rung names a picture; a shell's is ShellDrawName
	Screen   string // "" for the page of a shell drawn alone
	State    string // "" is the screen's own page
	Shell    string // the shell whose own page was drawn; "" for a page of a screen
	Mode     string // light or dark
	Width    int
	Target   string // what the command wrote as the draw's target, a text or a number, kept as text; "" for none
	Findings []Finding
}

// Measure is a decoded measure.json: the browser that drew, and the draws in the order they were asked for.
type Measure struct {
	Browser string
	Draws   []Draw
}

const id = `[a-z][a-z0-9]*(?:-[a-z0-9]+)*`

var drawName = regexp.MustCompile(`^(` + id + `)\.(_|` + id + `)\.(light|dark)\.([1-9][0-9]{1,4})\.png$`)

// shellSlot is what the name of a shell's draw holds where a screen's holds its state. A state id has no underscore,
// and "_" alone is the screen's own page, so no draw of a screen has the name of a draw of a shell, whatever the
// screens and the shells are called.
const shellSlot = "_shell"

var shellDrawName = regexp.MustCompile(`^(` + id + `)\.` + shellSlot + `\.(light|dark)\.([1-9][0-9]{1,4})\.png$`)

// DrawName is the name of the draw of a screen's page, or of the page of one of its states, in a mode at a width.
func DrawName(screen, state, mode string, width int) string {
	if state == "" {
		state = "_"
	}
	return screen + "." + state + "." + mode + "." + strconv.Itoa(width) + ".png"
}

// ShellDrawName is the name of the draw of the page of a shell drawn alone, in a mode at a width:
// <shell>._shell.<mode>.<width>.png.
func ShellDrawName(shell, mode string, width int) string {
	return shell + "." + shellSlot + "." + mode + "." + strconv.Itoa(width) + ".png"
}

// scalar is a JSON text or number, kept as text.
type scalar string

func (s *scalar) UnmarshalJSON(b []byte) error {
	switch {
	case len(b) > maxTarget:
		return fmt.Errorf("a target is over %d bytes", maxTarget)
	case string(b) == "null":
		*s = ""
	case len(b) > 0 && b[0] == '"':
		var text string
		if err := json.Unmarshal(b, &text); err != nil {
			return err
		}
		*s = scalar(text)
	case len(b) > 0 && (b[0] == '-' || (b[0] >= '0' && b[0] <= '9')):
		*s = scalar(b)
	default:
		return errors.New("a target is neither a text nor a number")
	}
	return nil
}

// Decode reads a measure.json, the result of a realm's draw command:
//
//	{"browser": "chromium N", "draws": [{"name": "home._.light.390.png", "target": …, "findings": [{"rule", "key",
//	"element", "what", "value"}]}]}
//
// want names the draws that were asked for (DrawName, or ShellDrawName for a shell drawn alone). The result holds each
// of them once, in the order of want. It
// refuses a file over MaxBytes, a field it does not know, a draw that was not asked for, that is missing or that is
// written twice, a draw with no list of findings or with more than MaxFindings, a rule that is not a rendered rule
// (so a static rule too), a key that is not of its rule, and a text over its bound. An error is one line with a bound.
func Decode(r io.Reader, want []string) (Measure, error) {
	asked := map[string]int{}
	draws := make([]Draw, len(want))
	for i, name := range want {
		if _, twice := asked[name]; twice {
			return Measure{}, fmt.Errorf("uimeasure: the draw %s is asked for twice", name)
		}
		asked[name] = i
		if m := shellDrawName.FindStringSubmatch(name); m != nil {
			width, _ := strconv.Atoi(m[3])
			draws[i] = Draw{Name: name, Shell: m[1], Mode: m[2], Width: width}
			continue
		}
		m := drawName.FindStringSubmatch(name)
		if m == nil {
			return Measure{}, fmt.Errorf("uimeasure: %s names no draw, which is <screen>.<state or _>.<light or dark>.<width>.png, or <shell>.%s.<light or dark>.<width>.png", short(name), shellSlot)
		}
		width, _ := strconv.Atoi(m[4])
		draws[i] = Draw{Name: name, Screen: m[1], State: strings.TrimPrefix(m[2], "_"), Mode: m[3], Width: width}
	}

	data, err := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	if err != nil {
		return Measure{}, fmt.Errorf("measure.json: %s", short(err.Error()))
	}
	if len(data) > MaxBytes {
		return Measure{}, fmt.Errorf("measure.json is over %d MiB", MaxBytes>>20)
	}
	var raw struct {
		Browser string `json:"browser"`
		Draws   []struct {
			Name     string    `json:"name"`
			Target   scalar    `json:"target"`
			Findings []Finding `json:"findings"`
		} `json:"draws"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return Measure{}, fmt.Errorf("measure.json: %s", short(err.Error()))
	}
	if _, err := dec.Token(); err != io.EOF {
		return Measure{}, errors.New("measure.json holds text after the result")
	}
	if raw.Browser == "" || len(raw.Browser) > maxBrowser {
		return Measure{}, fmt.Errorf("measure.json: the browser's name is empty or over %d bytes", maxBrowser)
	}

	written := map[string]bool{}
	for _, d := range raw.Draws {
		i, ok := asked[d.Name]
		if !ok {
			return Measure{}, fmt.Errorf("measure.json holds the draw %s, which was not asked for", short(d.Name))
		}
		if written[d.Name] {
			return Measure{}, fmt.Errorf("measure.json holds the draw %s twice", d.Name)
		}
		written[d.Name] = true
		if d.Findings == nil {
			return Measure{}, fmt.Errorf("measure.json: the draw %s has no list of findings", d.Name)
		}
		if len(d.Findings) > MaxFindings {
			return Measure{}, fmt.Errorf("measure.json: the draw %s has %d findings, over %d", d.Name, len(d.Findings), MaxFindings)
		}
		for j, f := range d.Findings {
			if problem := checkFinding(f); problem != "" {
				return Measure{}, fmt.Errorf("measure.json: finding %d of the draw %s: %s", j+1, d.Name, problem)
			}
		}
		draws[i].Target, draws[i].Findings = string(d.Target), d.Findings
	}
	for _, name := range want {
		if !written[name] {
			return Measure{}, fmt.Errorf("measure.json holds no draw %s", name)
		}
	}
	return Measure{Browser: raw.Browser, Draws: draws}, nil
}

// checkFinding is what is wrong with a finding, or "".
func checkFinding(f Finding) string {
	switch {
	case !slices.Contains(ruleOrder, f.Rule):
		return "the rule " + short(f.Rule) + " is no rendered rule"
	case f.Key != f.Rule && !strings.HasPrefix(f.Key, f.Rule+" "):
		return "the key " + short(f.Key) + " is not of the rule " + f.Rule
	case len(f.Key) > maxKey:
		return fmt.Sprintf("the key is over %d bytes", maxKey)
	case len(f.Element) > maxElement:
		return fmt.Sprintf("the element is over %d bytes", maxElement)
	case len(f.What) > maxWhat:
		return fmt.Sprintf("the what is over %d bytes", maxWhat)
	}
	return ""
}

// short is a text of the file in an error: quoted, so it holds no line break, and cut at 80 characters.
func short(s string) string {
	return strconv.Quote(cut(strings.ToValidUTF8(s, "�"), 80))
}
