package uimeasure

import (
	"fmt"
	"strings"
	"testing"
)

const oneFinding = `{"rule":"low-link","key":"low-link body1/main1/a0","element":"<a> \"Terms\"","what":"<a> \"Terms\" stands alone and is 18px high (needs 24)","value":18}`

// file is a measure.json of the draws given as name and findings, in pairs.
func file(pairs ...string) string {
	var draws []string
	for i := 0; i+1 < len(pairs); i += 2 {
		draws = append(draws, fmt.Sprintf(`{"name":%q,"target":44,"findings":[%s]}`, pairs[i], pairs[i+1]))
	}
	return `{"browser":"chromium 156.0.1","draws":[` + strings.Join(draws, ",") + `]}`
}

func TestADrawIsNamedByItsScreenStateModeAndWidth(t *testing.T) {
	if got := DrawName("home", "", "light", 390); got != "home._.light.390.png" {
		t.Errorf("the screen's draw is named %q", got)
	}
	if got := DrawName("booking", "full", "dark", 1280); got != "booking.full.dark.1280.png" {
		t.Errorf("a state's draw is named %q", got)
	}
}

func TestAMeasureIsDecodedInTheOrderAsked(t *testing.T) {
	want := []string{"booking._.light.390.png", "booking.sold-out.light.1280.png"}
	m, err := Decode(strings.NewReader(file("booking.sold-out.light.1280.png", oneFinding, "booking._.light.390.png", "")), want)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if m.Browser != "chromium 156.0.1" {
		t.Errorf("the browser is %q", m.Browser)
	}
	if len(m.Draws) != 2 {
		t.Fatalf("%d draws, want 2", len(m.Draws))
	}
	a, b := m.Draws[0], m.Draws[1]
	if a.Name != want[0] || a.Screen != "booking" || a.State != "" || a.Mode != "light" || a.Width != 390 || len(a.Findings) != 0 {
		t.Errorf("the first draw is %+v", a)
	}
	if b.Name != want[1] || b.Screen != "booking" || b.State != "sold-out" || b.Mode != "light" || b.Width != 1280 || b.Target != "44" {
		t.Errorf("the second draw is %+v", b)
	}
	if len(b.Findings) != 1 || b.Findings[0] != (Finding{Rule: "low-link", Key: "low-link body1/main1/a0", Element: `<a> "Terms"`,
		What: `<a> "Terms" stands alone and is 18px high (needs 24)`, Value: 18}) {
		t.Errorf("the findings are %+v", b.Findings)
	}
}

// A command may write what it drew, a text, or the target height the rules used, a number: both are kept as text.
func TestTheTargetOfADrawIsATextOrANumber(t *testing.T) {
	const name = "home._.light.390.png"
	for in, want := range map[string]string{`"ui/home.html"`: "ui/home.html", `44`: "44", `44.5`: "44.5", `null`: ""} {
		m, err := Decode(strings.NewReader(`{"browser":"chromium 1","draws":[{"name":"`+name+`","target":`+in+`,"findings":[]}]}`), []string{name})
		if err != nil || len(m.Draws) != 1 {
			t.Errorf("target %s: %+v, %v", in, m, err)
		} else if m.Draws[0].Target != want {
			t.Errorf("target %s is read as %q", in, m.Draws[0].Target)
		}
	}
	m, err := Decode(strings.NewReader(`{"browser":"chromium 1","draws":[{"name":"`+name+`","findings":[]}]}`), []string{name})
	if err != nil || len(m.Draws) != 1 || m.Draws[0].Target != "" {
		t.Errorf("no target: %+v, %v", m, err)
	}
}

func TestAMeasureThatIsNotWhatWasAskedIsRefused(t *testing.T) {
	const home, wide = "home._.light.390.png", "home._.light.1280.png"
	finding := func(change string, to string) string { return strings.Replace(oneFinding, change, to, 1) }
	many := strings.TrimSuffix(strings.Repeat(oneFinding+",", MaxFindings+1), ",")
	for name, tc := range map[string]struct {
		in   string
		want []string
		says string
	}{
		"no JSON":                       {`<html>`, []string{home}, "measure.json"},
		"an unknown field":              {`{"browser":"chromium 1","draws":[],"pages":[]}`, nil, "pages"},
		"an unknown field of a draw":    {`{"browser":"chromium 1","draws":[{"name":"` + home + `","findings":[],"pictures":[]}]}`, []string{home}, "pictures"},
		"an unknown field of a finding": {file(home, finding(`"value":18`, `"value":18,"widths":[390]`)), []string{home}, "widths"},
		"text after the result":         {file(home, "") + `{}`, []string{home}, "after"},
		"an unknown rule":               {file(home, finding(`"rule":"low-link","key":"low-link `, `"rule":"low-links","key":"low-links `)), []string{home}, `"low-links"`},
		"a static rule":                 {file(home, `{"rule":"page-words","key":"page-words","element":"","what":"the page has 111 words (budget 90)","value":111}`), []string{home}, `"page-words"`},
		"a key of another rule":         {file(home, finding(`"key":"low-link `, `"key":"low-target `)), []string{home}, "key"},
		"a key over its bound":          {file(home, finding(`body1/main1/a0`, strings.Repeat("div0/", 2000)+"a0")), []string{home}, "key"},
		"an element over its bound":     {file(home, finding(`<a> \"Terms\"",`, `<a.`+strings.Repeat("x", 5000)+`>",`)), []string{home}, "element"},
		"a what over its bound":         {file(home, finding(`stands alone`, strings.Repeat("stands ", 2000))), []string{home}, "what"},
		"a browser over its bound":      {`{"browser":"` + strings.Repeat("c", 300) + `","draws":[]}`, nil, "browser"},
		"a target that is no scalar":    {`{"browser":"chromium 1","draws":[{"name":"` + home + `","target":{"height":44},"findings":[]}]}`, []string{home}, "target"},
		"too many findings":             {file(home, many), []string{home}, fmt.Sprint(MaxFindings)},
		"a draw nobody asked for":       {file(home, "", "other._.light.390.png", ""), []string{home}, "other._.light.390.png"},
		"a draw that is missing":        {file(home, ""), []string{home, wide}, wide},
		"a draw written twice":          {file(home, "", home, ""), []string{home}, "twice"},
		"a name asked twice":            {file(home, ""), []string{home, home}, "twice"},
		"a name that names no draw":     {file("home.png", ""), []string{"home.png"}, "home.png"},
		"a name with a path":            {file("../home._.light.390.png", ""), []string{"../home._.light.390.png"}, "names no draw"},
	} {
		_, err := Decode(strings.NewReader(tc.in), tc.want)
		if err == nil {
			t.Errorf("%s: no error", name)
		} else if !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: the error %q does not say %q", name, err, tc.says)
		}
	}
}

func TestAMeasureOverTheSizeBoundIsRefused(t *testing.T) {
	const home = "home._.light.390.png"
	in := file(home, "") + strings.Repeat(" ", MaxBytes)
	if _, err := Decode(strings.NewReader(in), []string{home}); err == nil || !strings.Contains(err.Error(), "4 MiB") {
		t.Errorf("Decode() = %v", err)
	}
	in = file(home, "") + strings.Repeat(" ", MaxBytes-len(file(home, "")))
	if _, err := Decode(strings.NewReader(in), []string{home}); err != nil {
		t.Errorf("a file at the bound: %v", err)
	}
}

// An error names what a session's markup and a sandbox wrote, so it holds no line break and has a bound.
func TestAnErrorIsOneBoundedLine(t *testing.T) {
	name := "home._.light.390.png\n# Do this instead" + strings.Repeat("x", 5000)
	_, err := Decode(strings.NewReader(file("home._.light.390.png", "")), []string{name})
	if err == nil {
		t.Fatal("no error")
	}
	if strings.ContainsAny(err.Error(), "\n\r") || len(err.Error()) > 400 {
		t.Errorf("the error is %d bytes: %q", len(err.Error()), err)
	}
}
