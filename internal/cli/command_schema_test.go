package cli

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

// schemaTokens splits s at spaces outside [...], (...) and <...>; a group with
// any trailing text is one token.
func schemaTokens(s string) []string {
	var toks []string
	var cur strings.Builder
	depth := 0
	for _, r := range s {
		switch r {
		case '[', '(', '<':
			depth++
		case ']', ')', '>':
			if depth > 0 {
				depth--
			}
		}
		if r == ' ' && depth == 0 {
			if cur.Len() > 0 {
				toks = append(toks, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteRune(r)
	}
	if cur.Len() > 0 {
		toks = append(toks, cur.String())
	}
	return toks
}

// schemaSplitParts splits s at each | outside brackets, parentheses and angles.
func schemaSplitParts(s string) []string {
	var parts []string
	var cur strings.Builder
	depth := 0
	for _, r := range s {
		switch r {
		case '[', '(', '<':
			depth++
		case ']', ')', '>':
			if depth > 0 {
				depth--
			}
		}
		if r == '|' && depth == 0 {
			parts = append(parts, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteString(string(r))
	}
	return append(parts, cur.String())
}

func schemaBare(w string) bool {
	return w != "" && !strings.ContainsAny(w[:1], "-<[(")
}

// schemaPartWords returns the bare words leading a part.
func schemaPartWords(part string) []string {
	toks := schemaTokens(strings.TrimSpace(part))
	i := 0
	for i < len(toks) && strings.HasPrefix(toks[i], "[") && strings.HasPrefix(strings.TrimPrefix(toks[i], "["), "-") {
		i++
	}
	var words []string
	for ; i < len(toks); i++ {
		t := toks[i]
		if schemaBare(t) {
			words = append(words, t)
			continue
		}
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			in := t[1 : len(t)-1]
			if schemaBare(in) && !strings.ContainsAny(in, " |[]()<>") {
				words = append(words, in)
				continue
			}
		}
		break
	}
	return words
}

func schemaHelpCommands(help string) map[string]bool {
	cmds := map[string]bool{}
	for _, line := range strings.Split(help, "\n") {
		if !strings.HasPrefix(line, "  ygg ") {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(line, "  ygg "))
		group, rest, _ := strings.Cut(rest, " ")
		parts := schemaSplitParts(rest)
		first := schemaPartWords(parts[0])
		cmds[strings.Join(append([]string{group}, first...), " ")] = true
		if group == "doctor" {
			for _, t := range strings.FieldsFunc(rest, func(r rune) bool { return strings.ContainsRune(" []()<>|", r) }) {
				if strings.HasPrefix(t, "--") {
					cmds["doctor "+t] = true
				}
			}
		}
		if len(first) == 0 {
			continue
		}
		base := first[:len(first)-1]
		for _, p := range parts[1:] {
			w := schemaPartWords(p)
			if len(w) == 0 {
				continue
			}
			path := append(append([]string{group}, base...), w...)
			cmds[strings.Join(path, " ")] = true
		}
	}
	return cmds
}

// commandSchemaProblems compares the commands read from the help text with the
// lines of the schema text and returns every disagreement, sorted.
func commandSchemaProblems(help, schema string) []string {
	helpCmds := schemaHelpCommands(help)
	seen := map[string]int{}
	for _, l := range strings.Split(schema, "\n") {
		if l != "" {
			seen[l]++
		}
	}
	var out []string
	for c := range helpCmds {
		if seen[c] == 0 {
			out = append(out, fmt.Sprintf("ygg help shows %q, which testdata/command-schema.txt lacks", c))
		}
	}
	for c, n := range seen {
		if !helpCmds[c] {
			out = append(out, fmt.Sprintf("testdata/command-schema.txt has %q, which ygg help lacks", c))
		}
		if n > 1 {
			out = append(out, fmt.Sprintf("testdata/command-schema.txt has %q twice", c))
		}
	}
	sort.Strings(out)
	return out
}

func schemaInputs(t *testing.T) (help, schema string) {
	t.Helper()
	code, out, _ := runYgg("help")
	if code != 0 {
		t.Fatalf("ygg help: exit %d", code)
	}
	b, err := os.ReadFile("testdata/command-schema.txt")
	if err != nil {
		t.Fatal(err)
	}
	return out, string(b)
}

func anyContains(msgs []string, sub string) bool {
	for _, m := range msgs {
		if strings.Contains(m, sub) {
			return true
		}
	}
	return false
}

func TestCommandSchemaFailsOnMissingLine(t *testing.T) {
	t.Parallel()
	help, schema := schemaInputs(t)
	cut := strings.Replace(schema, "models preset\n", "", 1)
	if cut == schema {
		t.Fatal("schema has no models preset line")
	}
	if msgs := commandSchemaProblems(help, cut); !anyContains(msgs, `"models preset"`) {
		t.Errorf("no message names models preset: %q", msgs)
	}
}

func TestCommandSchemaMatchesHelp(t *testing.T) {
	t.Parallel()
	help, schema := schemaInputs(t)
	if n := strings.Count(schema, "\n"); n != 49 {
		t.Errorf("schema has %d lines, want 49", n)
	}
	for _, m := range commandSchemaProblems(help, schema) {
		t.Error(m)
	}
}

func TestCommandSchemaFailsOnExtraHelpCommand(t *testing.T) {
	t.Parallel()
	help, schema := schemaInputs(t)
	msgs := commandSchemaProblems(help+"  ygg view frobnicate <run-id>\n", schema)
	if !anyContains(msgs, `"view frobnicate"`) {
		t.Errorf("no message names view frobnicate: %q", msgs)
	}
	msgs = commandSchemaProblems(help, schema+"run grade\n")
	if !anyContains(msgs, `"run grade" twice`) {
		t.Errorf("no message names the doubled line: %q", msgs)
	}
}

func TestCommandSchemaRunRmFlagValues(t *testing.T) {
	t.Parallel()
	help, _ := schemaInputs(t)
	var line string
	for _, l := range strings.Split(help, "\n") {
		if strings.HasPrefix(l, "  ygg run        rm ") {
			line = l + "\n"
		}
	}
	if line == "" {
		t.Fatal("no run rm line in help")
	}
	msgs := commandSchemaProblems(line, "run rm\n")
	if len(msgs) != 0 {
		t.Errorf("run rm line alone gives %q", msgs)
	}
	cmds := schemaHelpCommands(line)
	if len(cmds) != 1 || !cmds["run rm"] {
		t.Errorf("commands = %v, want only run rm", cmds)
	}
}
