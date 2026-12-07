package uimeasure

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
	"time"
)

// measureFixtures draws the fixtures in the browser of the folder env, as a realm's draw command would: the test's
// stand-in for one (testdata/draw.py) opens each page at each width, evaluates the embedded rules with cfg and
// writes a measure.json, which Decode reads.
func measureFixtures(t *testing.T, env string, cfg Config) Measure {
	t.Helper()
	dir := t.TempDir()
	rules, out, plan := filepath.Join(dir, "rules.js"), filepath.Join(dir, "measure.json"), filepath.Join(dir, "plan.json")
	if err := os.WriteFile(rules, Rules(), 0o600); err != nil {
		t.Fatal(err)
	}
	type drawn struct {
		Name   string `json:"name"`
		Page   string `json:"page"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
		Mode   string `json:"mode"`
	}
	var draws []drawn
	for _, p := range fixturePages {
		file, err := filepath.Abs(filepath.Join("testdata", p.file))
		if err != nil {
			t.Fatal(err)
		}
		page := (&url.URL{Scheme: "file", Path: file}).String()
		for _, w := range []struct {
			mode          string
			width, height int
		}{{"light", 390, 844}, {"light", 1280, 800}, {"dark", 390, 844}} {
			draws = append(draws, drawn{DrawName(p.screen, p.state, w.mode, w.width), page, w.width, w.height, w.mode})
		}
	}
	raw, err := json.Marshal(map[string]any{"rules": rules, "config": cfg, "out": out, "draws": draws})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plan, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(env, "venv", "bin", "python"), "-I", "-B", filepath.Join("testdata", "draw.py"), plan)
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_BROWSERS_PATH="+filepath.Join(env, "browsers"))
	if says, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the browser did not measure the fixtures: %v\n%s", err, says)
	}
	in, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	m, err := Decode(in, fixtureDraws())
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	return m
}

// The embedded rules, run in a real browser on the fixtures, find what the reference's table says. It runs only
// when YGG_UI_MEASURE_ENV names a folder that holds a headless browser, as the reference's script reads it:
// venv/bin/python with Playwright, and browsers/. It installs and downloads nothing.
func TestTheRulesInARealBrowser(t *testing.T) {
	env := os.Getenv("YGG_UI_MEASURE_ENV")
	if env == "" {
		t.Skip("SKIPPED, the rules did not run in a browser: YGG_UI_MEASURE_ENV names no folder with a headless browser " +
			"(venv/bin/python with Playwright, and browsers/). asgard's brand tools keep one in ~/.cache/asgard/brand/<hash>")
	}
	for _, part := range []string{filepath.Join("venv", "bin", "python"), "browsers"} {
		if _, err := os.Stat(filepath.Join(env, part)); err != nil {
			t.Fatalf("the folder of YGG_UI_MEASURE_ENV does not hold %s: %v", part, err)
		}
	}

	t.Run("the delta's numbers", func(t *testing.T) {
		m := measureFixtures(t, env, mustConfig(t, 12, 8, 24, 4, 65, 44))
		if !regexp.MustCompile(`^chromium [0-9.]+$`).MatchString(m.Browser) {
			t.Errorf("the browser is %q", m.Browser)
		}
		for _, d := range m.Draws {
			if d.Target != "44" {
				t.Errorf("%s: the rules used the target %q, want the config's 44", d.Name, d.Target)
			}
		}
		checkFixtures(t, Merge(m.Draws))
	})
	t.Run("no line limit", func(t *testing.T) {
		m := measureFixtures(t, env, mustConfig(t, 12, 8, 24, 4, 0, 44))
		checkFixtures(t, Merge(m.Draws), RuleLongLine)
	})
	t.Run("looser numbers", func(t *testing.T) {
		m := measureFixtures(t, env, mustConfig(t, 0, 4, 18, 0, 200, 30))
		checkFixtures(t, Merge(m.Draws), RuleTouchesTheSide, RuleLowTarget, RuleLongLine, RulePressablesTooNear, RuleLowLink, RuleBlocksTouch)
	})
}
