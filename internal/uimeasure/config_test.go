package uimeasure

import (
	"encoding/json"
	"maps"
	"math"
	"regexp"
	"slices"
	"testing"
)

func mustConfig(t *testing.T, side, pressables, linkHeight, blocks, lineChars, target float64) Config {
	t.Helper()
	c, err := NewConfig(side, pressables, linkHeight, blocks, lineChars, target)
	if err != nil {
		t.Fatalf("NewConfig: %v", err)
	}
	return c
}

// The config is written with the reference's own names, and static is always false.
func TestTheConfigIsWrittenWithTheReferencesNames(t *testing.T) {
	got, err := json.Marshal(mustConfig(t, 12, 8, 24, 4, 65, 44))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"side":12,"pressables":8,"link_height":24,"blocks":4,"line_chars":65,"target":44,"static":false}`
	if string(got) != want {
		t.Errorf("the config is\n%s\nwant\n%s", got, want)
	}
}

// With no line limit the config holds no line_chars: the function compares a line with nothing, and finds no fault.
func TestALineLimitOfZeroSwitchesTheLineRuleOff(t *testing.T) {
	got, err := json.Marshal(mustConfig(t, 12, 8, 24, 4, 0, 44))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"side":12,"pressables":8,"link_height":24,"blocks":4,"target":44,"static":false}`
	if string(got) != want {
		t.Errorf("the config is\n%s\nwant\n%s", got, want)
	}
}

// The config holds each key the function reads, but for the two word budgets, which only the static rules read.
func TestTheConfigHoldsWhatTheFunctionReads(t *testing.T) {
	_, function := functionText(t, Rules())
	reads := map[string]bool{}
	for _, m := range regexp.MustCompile(`\bcfg\.([a-z_]+)`).FindAllSubmatch(function, -1) {
		reads[string(m[1])] = true
	}
	for _, static := range []string{"paragraph_words", "page_words"} {
		if !reads[static] {
			t.Errorf("the function does not read %s any more", static)
		}
		delete(reads, static)
	}
	raw, err := json.Marshal(mustConfig(t, 12, 8, 24, 4, 65, 44))
	if err != nil {
		t.Fatal(err)
	}
	var written map[string]any
	if err := json.Unmarshal(raw, &written); err != nil {
		t.Fatal(err)
	}
	got, want := slices.Sorted(maps.Keys(written)), slices.Sorted(maps.Keys(reads))
	if !slices.Equal(got, want) {
		t.Errorf("the config writes %v, and the function reads %v", got, want)
	}
}

func TestANumberThatIsNoMeasureIsRefused(t *testing.T) {
	good := [6]float64{12, 8, 24, 4, 65, 44}
	names := [6]string{"side", "pressables", "link height", "blocks", "line limit", "target"}
	for i, name := range names {
		for _, bad := range []float64{-1, math.NaN(), math.Inf(1)} {
			n := good
			n[i] = bad
			if _, err := NewConfig(n[0], n[1], n[2], n[3], n[4], n[5]); err == nil {
				t.Errorf("%s %v: no error", name, bad)
			}
		}
	}
	if _, err := NewConfig(12, 8, 24, 4, 65, 0); err == nil {
		t.Error("a target height of 0: no error")
	}
	if _, err := NewConfig(0, 0, 0, 0, 0, 44); err != nil {
		t.Errorf("zeros but for the target: %v", err)
	}
}
