package fixture

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/ledger"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/run"
)

// tiny is the generator's own test fixture: a two-event run, made by hand.
const (
	tiny      = "testdata/tiny/1"
	tinyRun   = "20261201-090000-a1b2c3"
	tinyState = "stalled"
)

// clock is the fixed "now" of the tests.
var clock = time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

// rfc3339 finds every RFC 3339 time a generated file holds.
var rfc3339 = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})`)

func loadTiny(t *testing.T) *Template {
	t.Helper()
	tpl, err := Load(tiny)
	if err != nil {
		t.Fatalf("Load(%s) = %v", tiny, err)
	}
	return tpl
}

// generate generates tiny's stalled state into out, with since and now.
func generate(t *testing.T, out string, since time.Duration, now time.Time) {
	t.Helper()
	if err := Generate(loadTiny(t), tinyState, since, now, out); err != nil {
		t.Fatalf("Generate(%s, %v, %v) = %v", tinyState, since, now, err)
	}
}

// snapshot reads every file under dir, .git included, by its path from dir. A file's entry is its mode and its bytes.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			files[rel+"/"] = info.Mode().String()
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[rel] = info.Mode().String() + " " + string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// sameFiles fails t for each file that is in one snapshot and not the other, or differs.
func sameFiles(t *testing.T, a, b map[string]string) {
	t.Helper()
	for p, x := range a {
		y, ok := b[p]
		switch {
		case !ok:
			t.Errorf("%s: only in the first generation", p)
		case x != y:
			t.Errorf("%s differs:\n%s\n----\n%s", p, x, y)
		}
	}
	for p := range b {
		if _, ok := a[p]; !ok {
			t.Errorf("%s: only in the second generation", p)
		}
	}
}

// generateTwice generates tiny into the same folder twice, at now1 and now2: the output names its own folder, so
// both must be the same one. The first generation is moved aside before the second.
func generateTwice(t *testing.T, now1, now2 time.Time) (first, second map[string]string) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "out")
	generate(t, out, -1, now1)
	first = snapshot(t, out)
	if err := os.Rename(out, out+".first"); err != nil {
		t.Fatal(err)
	}
	generate(t, out, -1, now2)
	return first, snapshot(t, out)
}

func TestGenerateSameClock(t *testing.T) {
	a, b := generateTwice(t, clock, clock)
	for _, p := range []string{"factory.yaml", "visit.json", "proj/.git/HEAD", "proj/.git/index",
		"proj/.factory/runs/" + tinyRun + "/ledger.jsonl", "proj/.factory/runs/" + tinyRun + "/run.json"} {
		if _, ok := a[p]; !ok {
			t.Errorf("no %s in the output", p)
		}
	}
	sameFiles(t, a, b)
}

func TestGenerateTwoClocks(t *testing.T) {
	a, b := generateTwice(t, clock, clock.Add(24*time.Hour))
	if equal(a, b) {
		t.Fatal("two clocks a day apart gave the same files; want their times to differ")
	}
	ledgerPath := "proj/.factory/runs/" + tinyRun + "/ledger.jsonl"
	ha, hb := chainHashes(t, a[ledgerPath]), chainHashes(t, b[ledgerPath])
	for p := range a {
		a[p] = labelHashes(shiftDay(a[p], p == "visit.json"), ha)
	}
	for p := range b {
		b[p] = labelHashes(b[p], hb)
	}
	sameFiles(t, a, b)
}

func equal(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for p, x := range a {
		if b[p] != x {
			return false
		}
	}
	return true
}

// chainHashes is the hash of each line of a ledger snapshot (its mode first), in order: the hashes that hold the times.
func chainHashes(t *testing.T, entry string) []string {
	t.Helper()
	_, body, ok := strings.Cut(entry, " ")
	if !ok {
		t.Fatal("no ledger in the output")
	}
	var hs []string
	for _, line := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
		s := sha256.Sum256([]byte(line))
		hs = append(hs, hex.EncodeToString(s[:]))
	}
	return hs
}

// labelHashes writes each hash of hs as the name of its line, so two ledgers whose lines differ in time only read the
// same.
func labelHashes(s string, hs []string) string {
	for i, h := range hs {
		s = strings.ReplaceAll(s, h, "hash-of-line-"+strconv.Itoa(i+1))
	}
	return s
}

// shiftDay moves every RFC 3339 time in s a day on, keeping its form, and with visit, the last visit's ms too.
func shiftDay(s string, visit bool) string {
	s = rfc3339.ReplaceAllStringFunc(s, func(m string) string {
		tm, err := time.Parse(time.RFC3339Nano, m)
		if err != nil || !strings.HasSuffix(m, "Z") {
			return m
		}
		frac := rfc3339.FindStringSubmatch(m)[1]
		return tm.Add(24*time.Hour).UTC().Format("2006-01-02T15:04:05") + frac + "Z"
	})
	if visit {
		s = regexp.MustCompile(`"ms": (\d+)`).ReplaceAllStringFunc(s, func(m string) string {
			n, _ := strconv.ParseInt(strings.TrimPrefix(m, `"ms": `), 10, 64)
			return `"ms": ` + strconv.FormatInt(n+24*3600*1000, 10)
		})
	}
	return s
}

// textFiles is every file of out whose bytes are text a person or a tool reads: all but git's objects and index,
// which are compressed or binary.
func textFiles(t *testing.T, out string) map[string]string {
	t.Helper()
	files := map[string]string{}
	for p, entry := range snapshot(t, out) {
		if strings.HasSuffix(p, "/") || strings.HasPrefix(p, "proj/.git/objects/") || p == "proj/.git/index" {
			continue
		}
		_, body, _ := strings.Cut(entry, " ")
		files[p] = body
	}
	return files
}

func TestGenerateUTC(t *testing.T) {
	sp, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		t.Skipf("no time zone data: %v", err)
	}
	t.Setenv("TZ", "America/Sao_Paulo")
	local := time.Local
	time.Local = sp // TZ is read once, when the program starts; this is what it would have set
	t.Cleanup(func() { time.Local = local })
	out := filepath.Join(t.TempDir(), "out")
	generate(t, out, -1, clock.In(sp))
	n := 0
	for p, body := range textFiles(t, out) {
		for _, m := range rfc3339.FindAllString(body, -1) {
			n++
			if !strings.HasSuffix(m, "Z") {
				t.Errorf("%s: time %s is not UTC", p, m)
			}
		}
	}
	if n < 4 { // two in the ledger, created and updated in run.json
		t.Errorf("found %d times in the output, want at least 4", n)
	}
}

// readLedger reads the ledger tiny generated in out.
func readLedger(t *testing.T, out string) []gungnir.Event {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(run.Dir(filepath.Join(out, "proj"), tinyRun), "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var events []gungnir.Event
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		var e gungnir.Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		events = append(events, e)
	}
	return events
}

func TestSinceZero(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	generate(t, out, 0, clock)
	events := readLedger(t, out)
	if len(events) != 2 {
		t.Fatalf("the ledger has %d events, want 2", len(events))
	}
	if last := events[1].Time; !last.Equal(clock) {
		t.Errorf("the last event is at %v, want now, %v", last, clock)
	}
	if first := events[0].Time; !first.Equal(clock.Add(-1500 * time.Millisecond)) {
		t.Errorf("the first event is at %v, want 1.5 s before now", first)
	}
}

func TestSinceDefault(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	generate(t, out, -1, clock)
	if last := readLedger(t, out)[1].Time; !last.Equal(clock.Add(-2 * time.Hour)) {
		t.Errorf("the last event is at %v, want the state's default, 2 h before now", last)
	}
}

func TestLedgerVerifies(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	generate(t, out, -1, clock)
	dir := run.Dir(filepath.Join(out, "proj"), tinyRun)
	st, err := run.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	head, err := ledger.Verify(filepath.Join(dir, "ledger.jsonl"), st.Ledger)
	if err != nil {
		t.Fatalf("ledger.Verify = %v", err)
	}
	if head != st.Ledger || head.Seq != 2 {
		t.Errorf("the ledger's head is %+v, run.json's anchor %+v; want the same, at line 2", head, st.Ledger)
	}
}

func TestNoPlaceholderLeft(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	generate(t, out, -1, clock)
	for p, body := range textFiles(t, out) {
		if strings.Contains(body, "@@") {
			t.Errorf("%s holds @@:\n%s", p, body)
		}
	}
}

func TestVisit(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	generate(t, out, -1, clock)
	data, err := os.ReadFile(filepath.Join(out, "visit.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Key   string `json:"key"`
		Value struct {
			MS    int64  `json:"ms"`
			State string `json:"state"`
		} `json:"value"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	// The run started at now - 2 h - 1.5 s; the operator last looked 1 s after, while the run was running.
	start := clock.Add(-2*time.Hour - 1500*time.Millisecond)
	if v.Key != "ygg-graph-seen:"+tinyRun || v.Value.MS != start.Add(time.Second).UnixMilli() || v.Value.State != "running" {
		t.Errorf("visit.json = %s; want the key of run %s, ms %d and state running", data, tinyRun, start.Add(time.Second).UnixMilli())
	}
}

// TestTinyIsARun checks the hand-made fixture against what Odin would have written: the config parses, the pack's hash
// is the one the run pinned, and the config's hash is the one run.json and run_started hold.
func TestTinyIsARun(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	generate(t, out, -1, clock)
	cfgPath := filepath.Join(out, "factory.yaml")
	cfg, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := schema.ParseFactory(cfgPath, cfg, adapters.All); err != nil {
		t.Errorf("factory.yaml: %v", err)
	}
	st, err := run.LoadState(run.Dir(filepath.Join(out, "proj"), tinyRun))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(cfg)
	if want := hex.EncodeToString(sum[:]); st.ConfigSHA256 != want || readLedger(t, out)[0].ConfigHash != want {
		t.Errorf("config_sha256 %s, run_started's %s; want both the sha256 of factory.yaml, %s", st.ConfigSHA256, readLedger(t, out)[0].ConfigHash, want)
	}
	if st.ConfigPath != cfgPath || st.GraphDir != filepath.Join(out, "store", "graphs", "tiny") || st.Root != filepath.Join(out, "proj") {
		t.Errorf("run.json's paths are %s, %s, %s; want them in %s", st.ConfigPath, st.GraphDir, st.Root, out)
	}
	h, err := realm.Hash(st.GraphDir)
	if err != nil {
		t.Fatal(err)
	}
	if h != st.GraphPackSHA256 {
		t.Errorf("the pack's hash is %s, the run pinned %s", h, st.GraphPackSHA256)
	}
	// The viewer reads the pack as the same when its graph.yaml is the one the run pinned.
	graph, err := os.ReadFile(filepath.Join(st.GraphDir, "graph.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256(graph); hex.EncodeToString(sum[:]) != st.GraphSHA256 {
		t.Errorf("the pack's graph.yaml has sha256 %x, the run pinned %s", sum, st.GraphSHA256)
	}
}

func TestOutMustBeEmpty(t *testing.T) {
	out := t.TempDir()
	if err := os.WriteFile(filepath.Join(out, "kept.txt"), []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Generate(loadTiny(t), tinyState, -1, clock, out); err == nil {
		t.Fatal("Generate into a folder that holds a file: no error")
	}
	if data, err := os.ReadFile(filepath.Join(out, "kept.txt")); err != nil || string(data) != "mine\n" {
		t.Errorf("the file in the folder is now %q, %v; want it as it was", data, err)
	}
}

func TestGenerateRefuses(t *testing.T) {
	tpl := loadTiny(t)
	for name, c := range map[string]struct {
		state string
		since time.Duration
		now   time.Time
	}{
		"an unknown state":      {"waiting", -1, clock},
		"a clock finer than ms": {tinyState, -1, clock.Add(time.Microsecond)},
		"a since finer than ms": {tinyState, time.Microsecond, clock},
		"no clock":              {tinyState, -1, time.Time{}},
	} {
		err := Generate(tpl, c.state, c.since, c.now, filepath.Join(t.TempDir(), "out"))
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		t.Logf("%s: %v", name, err)
	}
}

func TestParseDuration(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"0": 0, "2h": 2 * time.Hour, "1d15h": 39 * time.Hour, "1d": 24 * time.Hour, "90s": 90 * time.Second, "1500ms": 1500 * time.Millisecond,
	} {
		if got, err := ParseDuration(in); err != nil || got != want {
			t.Errorf("ParseDuration(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	// 36500d2000000h and 1d2562047h are longer than a Duration holds: their sum must not wrap round to a short one.
	for _, in := range []string{"", "-2h", "1d-2h", "d", "2x", "1.5d", "36500d1ms", "36500d2000000h", "1d2562047h"} {
		if got, err := ParseDuration(in); err == nil {
			t.Errorf("ParseDuration(%q) = %v; want an error", in, got)
		}
	}
}

// TestLoadRefuses copies tiny, breaks one file, and checks that Load refuses it.
func TestLoadRefuses(t *testing.T) {
	ledgerFile := "template/proj/.factory/runs/" + tinyRun + "/ledger.jsonl"
	for name, c := range map[string]struct{ file, old, new string }{
		"a ledger line with seq":         {ledgerFile, `{"time"`, `{"seq":1,"time"`},
		"a ledger line with no time":     {ledgerFile, `"time":"@@T+1500@@",`, ``},
		"an unknown ledger field":        {ledgerFile, `"event":"node_started"`, `"event":"node_started","colour":"red"`},
		"a ledger line of another run":   {ledgerFile, `"ygg.run.id":"` + tinyRun + `","ygg.node.id"`, `"ygg.run.id":"20261201-090000-ffffff","ygg.node.id"`},
		"an event after the last one":    {ledgerFile, `@@T+0@@`, `@@T+2000@@`},
		"an unknown placeholder":         {"template/factory.yaml", `@@ROOT@@/store/spend`, `@@HOME@@/spend`},
		"a hash of a missing file":       {"template/proj/.factory/runs/" + tinyRun + "/run.json", `@@SHA256:factory.yaml@@`, `@@SHA256:nothing.yaml@@`},
		"a placeholder in a commit":      {"template/proj/umbrella.yaml", `owner: ouroboric-dev`, `owner: "@@ROOT@@"`},
		"a commit of a missing file":     {"template/git.yaml", `[umbrella.yaml]`, `[umbrella.yaml, missing.txt]`},
		"a last visit that is not named": {"fixture.yaml", `last_visit: before-design`, `last_visit: at-gate`},
		"an unknown fixture field":       {"fixture.yaml", `golden: {}`, "golden: {}\ncolour: red"},
		"a short golden digest":          {"fixture.yaml", `golden: {}`, `golden: {stalled: abc123}`},
		"a golden of no state":           {"fixture.yaml", `golden: {}`, `golden: {gone: ` + strings.Repeat("a", 64) + `}`},
		"a bad run id":                   {"fixture.yaml", `run: 20261201-090000-a1b2c3`, `run: tiny-run`},
		"a run.json of another schema":   {"template/proj/.factory/runs/" + tinyRun + "/run.json", `"ygg.run/v3"`, `"ygg.run/v9"`},
	} {
		t.Run(name, func(t *testing.T) {
			dir := copyTiny(t)
			p := filepath.Join(dir, filepath.FromSlash(c.file))
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(data, []byte(c.old)) {
				t.Fatalf("%s holds no %q", c.file, c.old)
			}
			if err := os.WriteFile(p, bytes.Replace(data, []byte(c.old), []byte(c.new), 1), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err = Load(dir)
			if err == nil {
				t.Fatal("Load: no error")
			}
			t.Log(err)
		})
	}
}

// TestLoadRefusesNames refuses a state or a last visit whose name is not lower-case letters, digits and dashes: a
// state's name is a folder of states/, so a name such as ../x would read outside the fixture.
func TestLoadRefusesNames(t *testing.T) {
	for _, c := range []struct{ old, new string }{
		{"stalled:", "../x:"}, {"stalled:", "Stalled:"}, {"before-design", "../x"}, {"before-design", "a b"},
	} {
		t.Run(c.old+" as "+c.new, func(t *testing.T) {
			dir := copyTiny(t)
			p := filepath.Join(dir, "fixture.yaml")
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, bytes.ReplaceAll(data, []byte(c.old), []byte(c.new)), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err = Load(dir)
			if err == nil {
				t.Fatal("Load: no error")
			}
			t.Log(err)
		})
	}
}

// TestLoadRefusesVisitFile refuses a template that holds visit.json: the generator writes it, the operator's last
// look, beside the template's files.
func TestLoadRefusesVisitFile(t *testing.T) {
	dir := copyTiny(t)
	if err := os.WriteFile(filepath.Join(dir, "template", "visit.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Load(dir)
	if err == nil || !strings.Contains(err.Error(), "visit.json") {
		t.Fatalf("Load = %v; want a refusal that names visit.json", err)
	}
}

// copyTiny copies tiny into a folder of the test's own and returns it.
func copyTiny(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "tiny")
	err := filepath.WalkDir(tiny, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(tiny, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dir, rel), 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, rel), data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dir
}
