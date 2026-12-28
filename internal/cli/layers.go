package cli

import (
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/ouroboric-dev/gungnir/layers"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/shell"
)

const (
	layersWord     = "ygg layers" // begins each line of the check
	layersParent   = "--parent"
	layersChildren = "--children"
)

// layersFlags are the options by which a message calls them. There is none for the address of the repository, so no message asks for it.
var layersFlags = layers.Flags{Parent: layersParent, Children: layersChildren}

// layersGroup runs ygg layers: what the layers above the repository of the current folder ask of it. It reads no factory.yaml.
func (c *command) layersGroup(args []string) int {
	return c.group("layers", args, map[string]func([]string) int{"check": c.layersCheck, "show": c.layersShow}, nil)
}

// layersCheck is the check of Gungnir's command layers, with its lines and its exit codes.
func (c *command) layersCheck(args []string) int {
	var parent *string
	children := false
	fs := flag.NewFlagSet(layersWord, flag.ContinueOnError)
	fs.SetOutput(io.Discard) // its messages repeat what was given
	misused := errors.New("each once")
	fs.BoolFunc(strings.TrimPrefix(layersChildren, "--"), "", func(value string) error {
		if children || value != "true" {
			return misused
		}
		children = true
		return nil
	})
	fs.Func(strings.TrimPrefix(layersParent, "--"), "", func(value string) error {
		if parent != nil {
			return misused
		}
		parent = &value
		return nil
	})
	switch err := fs.Parse(args); {
	case errors.Is(err, flag.ErrHelp):
		return c.layersHelp()
	case err != nil || fs.NArg() > 0:
		return c.layersMisused(fmt.Errorf("check takes %s and %s <owner>/<repository>, each once, and nothing else", layersChildren, layersParent))
	}
	r, err := c.resolveLayers(layers.Options{Source: c.layers.Source, Now: c.layers.Now, Parent: parent, Children: children})
	if layers.IsUsage(err) {
		return c.layersMisused(err)
	}
	return layers.Print(c.out, c.err, layersWord, r, err)
}

func (c *command) layersHelp() int {
	fmt.Fprint(c.out, groupHelp("layers"))
	return ExitDone
}

func (c *command) layersMisused(err error) int {
	shell.Tell(c.err, "%s: %v\n", layersWord, err)
	fmt.Fprint(c.err, groupHelp("layers"))
	return ExitRefused
}

func (c *command) resolveLayers(o layers.Options) (*layers.Result, error) {
	o.Flags = layersFlags
	r, err := layers.Resolve(c.ctx, o)
	if r == nil && c.ctx.Err() != nil {
		return nil, errors.New("it was stopped before the check ended")
	}
	return r, err
}

// layersShow prints what binds the repository: its chain, the rules, the merged data and the exceptions in force.
func (c *command) layersShow(args []string) int {
	switch {
	case len(args) > 0 && isHelp(args[0]):
		return c.layersHelp()
	case len(args) > 0:
		return c.layersMisused(errors.New("show takes no argument"))
	}
	o := c.layers
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	r, err := c.resolveLayers(o)
	switch {
	case layers.IsUsage(err):
		return c.layersMisused(err)
	case r == nil:
		return layers.Print(io.Discard, c.err, layersWord, nil, err)
	}
	c.showChain(r.Chain)
	c.showRules(r.Rules)
	c.showData(r.Data)
	c.showExceptions(r, o.Now)

	problems := 0
	for _, p := range r.Problems {
		if !p.Warning {
			problems++
		}
	}
	if problems > 0 || err != nil {
		s, rest := "s", ""
		if problems == 1 {
			s = ""
		}
		if err != nil {
			rest = ", and not all could be checked"
		}
		shell.Tell(c.out, "\n%d problem%s%s: ygg layers check says which\n", problems, s, rest)
	}
	return ExitDone
}

func (c *command) showChain(chain []layers.Level) {
	fmt.Fprint(c.out, "chain\n")
	rows := make([][3]string, len(chain))
	var wide [2]int
	for n, l := range chain {
		rows[n] = [3]string{layerName(l.Name), "address not known", cmp.Or(l.At, "working tree")}
		if l.Addr != (schema.Address{}) {
			rows[n][1] = layerText(l.Addr.String())
		}
		for i := range wide {
			wide[i] = max(wide[i], utf8.RuneCountInString(rows[n][i]))
		}
	}
	for _, row := range rows {
		shell.Tell(c.out, "  %-*s  %-*s  %s\n", wide[0], row[0], wide[1], row[1], row[2])
	}
}

// showRules prints the rules, which stand in the order of the chain.
func (c *command) showRules(rules []layers.Rule) {
	fmt.Fprint(c.out, "\nrules\n")
	for n, rule := range rules {
		if n == 0 || rule.Level != rules[n-1].Level {
			shell.Tell(c.out, "  %s\n", layerName(rule.Level))
		}
		shell.Tell(c.out, "    %s (%s) %s\n", rule.ID, rule.Word, layerText(rule.Title))
	}
	c.noneOf(len(rules))
}

func (c *command) showData(data layers.Merged) {
	fmt.Fprint(c.out, "\ndata\n")
	for _, path := range slices.Sorted(maps.Keys(data)) {
		shell.Tell(c.out, "  %s", layerText("standards/"+path))
		if v := data[path]; len(v.Map) > 0 || len(v.List) > 0 {
			fmt.Fprint(c.out, "\n")
			c.showValue("    ", "", v)
		} else {
			c.showValue(": ", "", v)
		}
	}
	c.noneOf(len(data))
}

func (c *command) showExceptions(r *layers.Result, now time.Time) {
	fmt.Fprint(c.out, "\nexceptions in force\n")
	in := exceptionsInForce(r, now)
	for _, e := range in {
		shell.Tell(c.out, "  %s  %s  (%s)  last day %s", layerText(e.id), e.rule, layerName(e.layer), e.last)
		if r.Chain[len(r.Chain)-1].Addr == (schema.Address{}) { // nobody can say whether the scope covers it
			names := make([]string, len(e.scope))
			for n, name := range e.scope {
				names[n] = layerName(name)
			}
			shell.Tell(c.out, "  scope %s", strings.Join(names, ", "))
		}
		fmt.Fprint(c.out, "\n")
	}
	c.noneOf(len(in))
}

// noneOf ends a part that has n entries.
func (c *command) noneOf(n int) {
	if n == 0 {
		fmt.Fprint(c.out, "  none\n")
	}
}

// showValue prints a merged value: a line for each scalar and each entry of a list, with the layer that set it. before stands
// at the start of each line, and key is the path of keys down to the value.
func (c *command) showValue(before, key string, v *layers.Value) {
	switch {
	case len(v.Map) > 0:
		for _, k := range slices.Sorted(maps.Keys(v.Map)) {
			next := k
			if !plainKey.MatchString(k) {
				next = inQuotes(k)
			}
			if key != "" {
				next = key + "." + next
			}
			c.showValue(before, next, v.Map[k])
		}
	case len(v.List) > 0:
		if key != "" {
			shell.Tell(c.out, "%s%s:\n", before, key)
			before += "  "
		}
		for _, e := range v.List {
			shell.Tell(c.out, "%s- %s  (%s)\n", before, layerJSON(e, layerText), layerName(e.Layer))
		}
	default:
		if key != "" {
			key += ": "
		}
		shell.Tell(c.out, "%s%s%s  (%s)\n", before, key, layerJSON(v, layerText), layerName(v.Layer))
	}
}

// layerJSON is a value on one line, as JSON but for a day, which has no quotes. text prints the value when it is a text itself.
func layerJSON(v *layers.Value, text func(string) string) string {
	var parts []string
	switch {
	case v.Map != nil:
		for _, k := range slices.Sorted(maps.Keys(v.Map)) {
			parts = append(parts, inQuotes(k)+":"+layerJSON(v.Map[k], inQuotes))
		}
		return "{" + strings.Join(parts, ",") + "}"
	case v.List != nil:
		for _, e := range v.List {
			parts = append(parts, layerJSON(e, inQuotes))
		}
		return "[" + strings.Join(parts, ",") + "]"
	}
	switch s := v.Scalar.(type) {
	case nil:
		return "null"
	case string:
		if day, ok := layerDayOf(s); ok && day != s {
			return day
		}
		return text(s)
	case json.Number:
		return s.String()
	default:
		return fmt.Sprint(s) // true or false
	}
}

// layerDayOf returns the day of a text that is one, or that is what the strict reader makes of a day without quotes.
func layerDayOf(s string) (string, bool) {
	day := strings.TrimSuffix(s, "T00:00:00Z")
	_, err := time.Parse(time.DateOnly, day)
	return day, err == nil
}

var plainKey = regexp.MustCompile(`^[A-Za-z0-9_/-]+$`)

// layerText is a text of a layer on one line. It stands in quotes, as in JSON, when it could be read as another value. A
// character that does not print is escaped. A text that holds a backslash is in quotes, so that no text looks like an escape, and so
// is one that holds two spaces in a row, which stand before the name of a layer.
func layerText(s string) string {
	_, day := layerDayOf(s)
	_, notFloat := strconv.ParseFloat(s, 64)
	_, notInt := strconv.ParseInt(s, 0, 64)
	word := slices.Contains([]string{"", "~", "true", "false", "null"}, strings.ToLower(s))
	if word || day || !isSyntax(notFloat) || !isSyntax(notInt) || strings.ContainsAny(s[:1], `"[{`) || strings.Contains(s, `\`) || strings.Contains(s, "  ") || strings.TrimSpace(s) != s {
		return inQuotes(s)
	}
	return escaped(s, "")
}

// isSyntax reports whether a text is no number, and not one that is only too large.
func isSyntax(err error) bool { return errors.Is(err, strconv.ErrSyntax) }

// layerName is the name of a layer, which may be that of a folder.
func layerName(s string) string {
	if strings.ContainsAny(s, " ()") {
		return inQuotes(s)
	}
	return layerText(s)
}

func inQuotes(s string) string { return `"` + escaped(s, `"\`) + `"` }

// escaped writes a character that does not print as \u...., and a backslash before each of special.
func escaped(s, special string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case strings.ContainsRune(special, r):
			b.WriteString(`\` + string(r))
		case unicode.IsPrint(r):
			b.WriteRune(r)
		default:
			for _, half := range utf16.Encode([]rune{r}) {
				fmt.Fprintf(&b, `\u%04x`, half)
			}
		}
	}
	return b.String()
}

// exceptionInForce is a record of an exceptions.yaml, with its last day.
type exceptionInForce struct {
	id, rule, layer, last string
	scope                 []string
}

// exceptionsInForce are the exceptions of the chain that cover its last repository on the day of now, in UTC. They are all those of
// that day when its address is not known. A layer makes exceptions from its own rules alone, for repositories below it, and each says
// what it is, why, and who approved it. The check reports a record that is none of this, and it is left out here.
func exceptionsInForce(r *layers.Result, now time.Time) []exceptionInForce {
	const path = "standards/urd/exceptions.yaml"
	today := now.UTC().Format(time.DateOnly)
	last := len(r.Chain) - 1
	checked := r.Chain[last].Addr
	var in []exceptionInForce
	for n, l := range r.Chain {
		data, err := schema.DecodeStrictYAML(path, l.Files[path])
		if err != nil {
			continue
		}
		records, _ := data.([]any)
		for _, record := range records {
			fields, _ := record.(map[string]any)
			text := func(field string) string { s, _ := fields[field].(string); return s }
			start, isDay := layerDayOf(text("date"))
			end, isEnd := layerDayOf(text("expires"))
			e := exceptionInForce{id: text("id"), rule: text("rule"), layer: l.Name, last: end}
			scope, _ := fields["scope"].([]any)
			for _, s := range scope {
				if name, ok := s.(string); ok {
					e.scope = append(e.scope, name)
				}
			}
			all := slices.Equal(e.scope, []string{"*"})
			own := slices.ContainsFunc(r.Rules, func(rule layers.Rule) bool { return rule.ID == e.rule && rule.Level == l.Name })
			switch {
			case !own || e.id == "" || !saysSomething(text("what")) || !saysSomething(text("why")) || !saysSomething(text("approved_by")):
			case len(e.scope) == 0 || len(e.scope) != len(scope) || !all && slices.Contains(e.scope, "*"):
			case !isDay || !isEnd || start > today || end < today: // days in this form stand in the order of their text
			case all || checked == (schema.Address{}) || n < last && slices.Contains(e.scope, checked.Name()):
				in = append(in, e)
			}
		}
	}
	return in
}

// saysSomething reports whether a reader sees a character of the text: no space, and none that takes no room of its own.
func saysSomething(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsPrint(r) && r != ' ' && !unicode.In(r, unicode.Mn, unicode.Other_Default_Ignorable_Code_Point)
	})
}
