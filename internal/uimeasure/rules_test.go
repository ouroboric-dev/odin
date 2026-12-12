package uimeasure

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/umbrellatest"
)

// referenceFunction is the SHA-256 of the reference's function text, from its line "(cfg) => {" to its end, at the
// commit the header of rules.js names. A change of the rules changes the reference first, then the copy and this.
const referenceFunction = "98c3986dede9be94c0acca167c0144516fe27ca9ff00d8c34b807109dfd16250"

// functionText is the header of a rules file and its function: the text from the line "(cfg) => {" to the end.
func functionText(t *testing.T, file []byte) (header, function []byte) {
	t.Helper()
	const first = "(cfg) => {\n"
	if bytes.HasPrefix(file, []byte(first)) {
		return nil, file
	}
	i := bytes.Index(file, []byte("\n"+first))
	if i < 0 {
		t.Fatalf("the file holds no line %q", strings.TrimSpace(first))
	}
	return file[:i+1], file[i+1:]
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// The embedded rules are the reference's function, byte for byte: a hand edit of the copy fails here, and where the
// reference is checked out beside the umbrella the two texts are compared.
func TestTheRulesAreTheReferenceFunction(t *testing.T) {
	_, function := functionText(t, Rules())
	if got := sum(function); got != referenceFunction {
		t.Errorf("the function of rules.js has the hash %s, and the reference's is %s: rules.js changes only together with the reference", got, referenceFunction)
	}

	path := os.Getenv("YGG_UI_MEASURE_REFERENCE")
	if path == "" {
		// The reference's repo is a sibling of the umbrella: <root>/ouroboric, with this repo in the umbrella at
		// <root>/yggdrasil. The check runs only when odin sits in an umbrella whose parent holds ouroboric; outside
		// an umbrella (a lone clone, a worktree of odin alone) it skips, and YGG_UI_MEASURE_REFERENCE names the file.
		ouroboric, _ := umbrellatest.Beside("ouroboric") // "" without it: the stat below fails and the test skips
		path = filepath.Join(ouroboric, "scripts", "ygg-ui-measure.js")
		if _, err := os.Stat(path); err != nil {
			t.Skipf("the reference %s is not on this machine, so only the pinned hash was checked; YGG_UI_MEASURE_REFERENCE names another path", path)
		}
	}
	reference, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the reference: %v", err)
	}
	if _, want := functionText(t, reference); !bytes.Equal(function, want) {
		t.Errorf("the function of rules.js differs from the function of %s (its hash is %s)", path, sum(want))
	}
}

// The header says where the function comes from, and the file stays one expression a browser evaluates: every line
// before the function is a comment.
func TestTheHeaderNamesTheReferenceCommit(t *testing.T) {
	header, _ := functionText(t, Rules())
	if len(header) == 0 {
		t.Fatal("rules.js has no header")
	}
	for line := range strings.Lines(string(header)) {
		if !strings.HasPrefix(line, "//") {
			t.Errorf("a line of the header is no comment: %q", line)
		}
	}
	text := strings.Join(strings.Fields(strings.ReplaceAll(string(header), "//", " ")), " ")
	if !regexp.MustCompile(`ouroboric-dev/ouroboric.* commit [0-9a-f]{40}\b`).MatchString(text) {
		t.Errorf("the header names no commit of the reference:\n%s", header)
	}
	if !strings.Contains(text, "changed only together with that reference") {
		t.Errorf("the header does not say when the function changes:\n%s", header)
	}
}

func TestRulesHashIsTheHashOfTheFile(t *testing.T) {
	file, err := os.ReadFile("rules.js")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(Rules(), file) {
		t.Error("Rules() is not the file rules.js")
	}
	if got, want := RulesHash(), sum(file); got != want {
		t.Errorf("RulesHash() = %q, want %q", got, want)
	}
}

// A caller cannot change the rules another caller gets.
func TestRulesIsACopy(t *testing.T) {
	a := Rules()
	if len(a) == 0 {
		t.Fatal("Rules() is empty")
	}
	a[0] = 'X'
	if Rules()[0] == 'X' {
		t.Error("a change of the bytes Rules() gave changed the rules")
	}
}
