package run

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

func startWithBrief(t *testing.T, cfgExtra, brief string) *Run {
	t.Helper()
	project := treetest.Project(t, "repos/app")
	o := Options{Project: project, Config: writeConfig(t, t.TempDir(), scriptedRoles+fullCaps+cfgExtra), Graph: toy(t)}
	if brief != "" {
		o.Brief = filepath.Join(t.TempDir(), "brief.md")
		if err := os.WriteFile(o.Brief, []byte(brief), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r, err := Start(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	return r
}

const runNameCfg = "run_name:\n  reference:\n    pattern: '^(B-[0-9]+)'\n"

func TestStartStoresReference(t *testing.T) {
	t.Parallel()
	r := startWithBrief(t, runNameCfg, "# B-498 the dashboard\n\nbody\n")
	if r.State.Reference != "B-498" {
		t.Errorf("Reference = %q, want B-498", r.State.Reference)
	}
}

func TestStartLeavesReferenceEmpty(t *testing.T) {
	t.Parallel()
	cases := map[string]struct{ cfg, brief string }{
		"no heading":  {runNameCfg, "B-498 no heading\n"},
		"no run_name": {"", "# B-498 title\n"},
		"no match":    {runNameCfg, "# other title\n"},
		"invalid":     {"run_name:\n  reference:\n    pattern: '^(.*)'\n", "# a/b\n"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if r := startWithBrief(t, c.cfg, c.brief); r.State.Reference != "" {
				t.Errorf("Reference = %q, want empty", r.State.Reference)
			}
		})
	}
}

func TestOldRunRecordLoadsAndSavesUnchanged(t *testing.T) {
	t.Parallel()
	r := startWithBrief(t, "", "")
	b, err := json.Marshal(r.State)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{`"reference"`, `"title"`, `"name"`} {
		if strings.Contains(string(b), k) {
			t.Errorf("empty state writes %s: %s", k, b)
		}
	}
	var back State
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	b2, _ := json.Marshal(&back)
	if string(b) != string(b2) {
		t.Errorf("round trip changed the record")
	}
}

func TestStateFieldsRoundTrip(t *testing.T) {
	t.Parallel()
	s := State{Reference: "B-1", Title: "T", Name: "N"}
	b, _ := json.Marshal(s)
	for _, k := range []string{`"reference":"B-1"`, `"title":"T"`, `"name":"N"`} {
		if !strings.Contains(string(b), k) {
			t.Errorf("missing %s in %s", k, b)
		}
	}
}
