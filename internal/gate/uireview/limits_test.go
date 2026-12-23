package uireview

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

// manyScreens is a design of thirty screens, each approved with a remark of n characters: with long remarks every
// entry fits a decisions file and the whole file does not.
func manyScreens(n int) (schema.UI, Choices) {
	var u schema.UI
	c := Choices{Verdict: Approve}
	for i := range 30 {
		id := fmt.Sprintf("screen-%d", i)
		u.Screens = append(u.Screens, schema.Screen{ID: id})
		c.Screens = append(c.Screens, ScreenChoice{ID: id, Verdict: Approve, Reason: strings.Repeat("x", n)})
	}
	return u, c
}

// ygg run approve reads a decisions file of 64 KiB at most, so a larger one is refused when it is saved.
func TestAFileTooLargeToBeReadIsRefused(t *testing.T) {
	u, c := manyScreens(2100)
	_, err := Decisions(u, 1, c)
	var refusal *ChoiceError
	if !errors.As(err, &refusal) || !strings.Contains(err.Error(), "64 KiB") {
		t.Errorf("Decisions() = %v", err)
	}
	u, c = manyScreens(1900)
	if _, err := Decisions(u, 1, c); err != nil {
		t.Errorf("a file that fits: %v", err)
	}
}

// The exported page writes the file itself, so it refuses the same. It runs where node is installed.
func TestTheExportedPageRefusesAFileTooLarge(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	var cases []Choices
	for _, n := range []int{2100, 1900} {
		_, c := manyScreens(n)
		cases = append(cases, c)
	}
	in, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	program := script + "\nconst cases = " + string(in) + ";\nconsole.log(JSON.stringify(cases.map(c => problem(c.screens.map(s => s.id), 1, c))));\n"
	if err := os.WriteFile(dir+"/page.js", []byte(program), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, dir+"/page.js").CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got []string
	if err := json.Unmarshal(out, &got); err != nil || len(got) != 2 {
		t.Fatalf("%v: %s", err, out)
	}
	if !strings.Contains(got[0], "64 KiB") || got[1] != "" {
		t.Errorf("problem() = %q", got)
	}
}
