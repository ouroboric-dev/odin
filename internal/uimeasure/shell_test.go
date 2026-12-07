package uimeasure

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// A shell drawn alone (change ui-design-quality, spec §4.2): its draws have names no draw of a screen has, its faults
// name the shell, and its reasons are written for the session of the outline, which wrote the shell.

func TestADrawOfAShellHasANameNoScreenHas(t *testing.T) {
	got := ShellDrawName("signed-in", "light", 390)
	if got != "signed-in._shell.light.390.png" {
		t.Errorf("the shell's draw is named %q", got)
	}
	// The slot of the state holds _shell, and a state id has no underscore: the name is of no screen and of no state.
	if drawName.MatchString(got) {
		t.Errorf("%s reads as the draw of a screen", got)
	}
	if !shellDrawName.MatchString(got) || shellDrawName.MatchString(DrawName("signed-in", "", "light", 390)) || shellDrawName.MatchString(DrawName("signed-in", "shell", "light", 390)) {
		t.Error("the names of a shell's draws and of a screen's are not told apart")
	}
}

func TestAMeasureOfAShellIsDecodedAsTheShells(t *testing.T) {
	want := []string{ShellDrawName("site", "light", 390), ShellDrawName("site", "light", 1280), ShellDrawName("site", "dark", 390)}
	const touch = `{"rule":"touches-the-side","key":"touches-the-side body1/nav0/a0","element":"<a> \"Albums\"","what":"<a> \"Albums\" touches the side of the window (needs 12)","value":4}`
	m, err := Decode(strings.NewReader(file(want[0], touch, want[1], "", want[2], "")), want)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if len(m.Draws) != 3 {
		t.Fatalf("%d draws, want 3", len(m.Draws))
	}
	for i, d := range m.Draws {
		if d.Name != want[i] || d.Shell != "site" || d.Screen != "" || d.State != "" {
			t.Errorf("draw %d is %+v, want the draw %s of the shell site, of no screen", i, d, want[i])
		}
	}
	if a, c := m.Draws[0], m.Draws[2]; a.Mode != "light" || a.Width != 390 || len(a.Findings) != 1 || c.Mode != "dark" || c.Width != 390 {
		t.Errorf("the first draw is %+v and the last %+v", a, c)
	}
	// A name that is neither a screen's nor a shell's is still refused.
	for _, bad := range []string{"site._shells.light.390.png", "_shell.site.light.390.png", "site._shell.light.png", "Site._shell.light.390.png"} {
		if _, err := Decode(strings.NewReader(file(bad, "")), []string{bad}); err == nil || !strings.Contains(err.Error(), "names no draw") {
			t.Errorf("Decode took the name %s: %v", bad, err)
		}
	}
}

func TestTheFaultsOfAShellNameTheShell(t *testing.T) {
	side := func(v float64) Finding {
		return Finding{Rule: RuleTouchesTheSide, Key: "touches-the-side body1/nav0/a0", Element: `<a> "Albums"`, What: `<a> "Albums" touches the side of the window (needs 12)`, Value: v}
	}
	near := Finding{Rule: RulePressablesTooNear, Key: "pressables-too-near body1/nav0/a0 body1/nav0/a1", Element: `<a> "Albums" and <a> "A photo"`,
		What: `<a> "Albums" and <a> "A photo" are 2px apart (needs 8)`, Value: 2}
	shell := func(mode string, width int, fs ...Finding) Draw {
		return Draw{Name: ShellDrawName("site", mode, width), Shell: "site", Mode: mode, Width: width, Findings: fs}
	}
	got := Merge([]Draw{shell("light", 390, near, side(4)), shell("light", 1280, side(6)), shell("dark", 390, near)})
	if len(got) != 2 {
		t.Fatalf("%d faults, want 2: %+v", len(got), got)
	}
	want := Fault{Shell: "site", Rule: RuleTouchesTheSide, Key: "touches-the-side body1/nav0/a0", Element: `<a> "Albums"`,
		What: `<a> "Albums" touches the side of the window (needs 12)`, Widths: []int{390, 1280}, Values: map[int]float64{390: 4, 1280: 6}, Place: InShell}
	if !reflect.DeepEqual(got[0], want) {
		t.Errorf("the fault of both widths is\n%+v\nwant\n%+v", got[0], want)
	}
	reasons := Reasons(got)
	wantReasons := []string{
		`The shell site at 390 and 1280 px, touches-the-side: <a> "Albums" touches the side of the window (needs 12)`,
		`The shell site at 390 px, pressables-too-near: <a> "Albums" and <a> "A photo" are 2px apart (needs 8)`,
	}
	if !slices.Equal(reasons, wantReasons) {
		t.Errorf("the reasons are\n%q\nwant\n%q", reasons, wantReasons)
	}

	// A shell and a screen of one name are two pages: the same key on each is two faults.
	both := Merge([]Draw{shell("light", 390, side(4)), draw("site", "", "light", 390, side(4))})
	if len(both) != 2 || both[0].Shell != "site" || both[0].Screen != "" || both[1].Screen != "site" || both[1].Shell != "" {
		t.Errorf("a shell and a screen named alike gave %+v, want one fault of each", both)
	}

	// The line after the bound names the shell too.
	var many []Fault
	for i := 0; i < MaxReasons+2; i++ {
		many = append(many, want)
	}
	if all := Reasons(many); len(all) != MaxReasons+1 || all[MaxReasons] != "And 2 more faults of the shell site that this list leaves out." {
		t.Errorf("the last of %d reasons is %q", len(all), all[len(all)-1])
	}
}
