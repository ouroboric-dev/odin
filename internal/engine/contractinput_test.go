package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// The contract input (change contract-input): the web realm keeps a copy of the API leaf's contract and names the
// check that compares the two; the API realm names the contract it owns. Both loops declare api_contract.
const apiContractNodes = `  - { id: api, kind: loop, repo: repos/api, role: implementer, prompt: p.md, attempts: 1, checks: [unit], input: [api_contract, rejection], output: ygg.implement/v1 }
  - { id: web, kind: loop, repo: repos/web, role: implementer, prompt: p.md, attempts: 1, checks: [contract], input: [api_contract, rejection], output: ygg.implement/v1, reviewers: [ { id: spec, role: reviewer, prompt: p.md, input: [api_contract, rejection], output: ygg.review/v1 } ] }
`

// recordedContract is the API leaf's contract at the commit the project records for it. The API's task changes its
// working copy and commits on the run's branch; the input is still the recorded file, which the acceptance run
// compares with.
const recordedContract = "openapi: 3.1.0\ninfo: { title: gallery, version: 1.0.0 }\npaths: { /api/auth/signup: { post: { summary: signup-with-a-password-of-8 } } }\n"

// contractRealms are the gallery's two realms, with the copy the web leaf keeps, the check that compares it, and the
// contract the API leaf owns. check is the web realm's contract check.
func contractRealms(check string) []realmFiles {
	realms := galleryRealms()
	realms[0].pack = strings.Replace(realms[0].pack, "checks:\n  unit:", "checks:\n  contract: [sh, -c, '"+strings.ReplaceAll(check, "'", "''")+"']\n  unit:", 1)
	realms[0].pack = strings.Replace(realms[0].pack, "  checks: [unit]\n", "  checks: [unit, contract]\n  contract_copy: { path: contracts/api.openapi.yaml, check: contract }\n", 1)
	realms[0].files["templates/leaf/contracts/api.openapi.yaml"] = "openapi: 3.1.0\n"
	realms[1].pack = strings.Replace(realms[1].pack, "  checks: [unit]\n", "  checks: [unit]\n  contract: openapi.yaml\n", 1)
	realms[1].files["templates/leaf/openapi.yaml"] = "openapi: 3.1.0\n"
	for i := range realms {
		realms[i].files["p.md"] = "Build.\n"
		realms[i].pack += sandboxLeaves[strings.Index(sandboxLeaves, "sandbox:\n"):]
	}
	return realms
}

// The web loop's implementer gets the API leaf's contract, as the project records it, in its leaf's input folder, and
// the section names the file, the leaf and the copy; the contract check and the reviewer find the same file there. Nothing of it is
// committed, and it is gone after the run. The API's loop, whose realm keeps no copy, is told it has none.
func TestTheWebLoopGetsTheRecordedAPIContractAndItsCheckComparesWithIt(t *testing.T) {
	t.Parallel()
	web := "test -f .ygg-inputs/api_contract/openapi.yaml && cp .ygg-inputs/api_contract/openapi.yaml seen.yaml && git status --porcelain --ignored > seen-status.txt"
	api := "test ! -e .ygg-inputs && echo changed > openapi.yaml && echo ok > api.txt"
	script := "steps:\n" + act("api", api, implemented) + act("web", web, implemented) +
		act("web-spec", "cmp .ygg-inputs/spec/api_contract/openapi.yaml seen.yaml", noFindings)
	r := startRealms(t, realmsSetup{nodes: apiContractNodes, realms: contractRealms("cmp .ygg-inputs/api_contract/openapi.yaml seen.yaml"), script: script, sandbox: &sandboxfake.Sandbox{},
		leaves:    map[string]string{"repos/web": "midgard-react", "repos/api": "helheim-go"},
		consumes:  map[string][]string{"repos/web": {"repos/api"}},
		leafFiles: map[string]map[string]string{"repos/api": {"openapi.yaml": recordedContract}}})
	ctx := context.Background()
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	if text := ledgerText(t, r); !strings.Contains(text, `"ygg.result":"contract: exit 0"`) {
		t.Errorf("the contract check did not find the file it compares with:\n%s", text)
	}
	recorded, err := git.Run(ctx, r.Project, "rev-parse", "HEAD:repos/api")
	if err != nil {
		t.Fatal(err)
	}
	for session, folder := range map[string]string{"web-1": ".ygg-inputs", "web-spec-1": ".ygg-inputs/spec"} {
		prompt := promptOf(t, r, session)
		for _, want := range []string{"## Input: api_contract", folder + "/api_contract/openapi.yaml", "repos/api", "openapi.yaml",
			recorded[:12], "contracts/api.openapi.yaml", "never retype it", "removed after the session"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("the prompt of %s lacks %q:\n%s", session, want, prompt)
			}
		}
		if strings.Contains(prompt, "signup-with-a-password-of-8") {
			t.Errorf("the contract's text is in the prompt of %s; it is a file of the leaf:\n%s", session, prompt)
		}
	}
	if prompt := promptOf(t, r, "api-1"); !strings.Contains(prompt, "## Input: api_contract\n\nNone: this leaf's realm keeps no copy of another leaf's contract") ||
		strings.Contains(prompt, ".ygg-inputs/api_contract") {
		t.Errorf("the API's implementer is given a contract to copy:\n%s", prompt)
	}

	leaf := r.RepoDir("repos/web")
	if b, err := os.ReadFile(filepath.Join(leaf, "seen.yaml")); err != nil || string(b) != recordedContract {
		t.Errorf("the session found %q (%v) in its input, want the contract the project records, not the API task's change", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(leaf, "seen-status.txt")); err != nil || !strings.Contains(string(b), "!! .ygg-inputs/") {
		t.Errorf("git did not ignore the input folder: %q, %v", b, err)
	}
	if _, err := os.Lstat(filepath.Join(leaf, ".ygg-inputs")); !os.IsNotExist(err) {
		t.Errorf("the input folder is still in the leaf: %v", err)
	}
	if files, err := git.Run(ctx, leaf, "ls-tree", "-r", "--name-only", "HEAD"); err != nil || strings.Contains(files, ".ygg-inputs") {
		t.Errorf("the input was committed: %q, %v", files, err)
	}
}

// A leaf with no contract to compare with gets none, and says why: a project with no API leaf, a consumed leaf whose
// recorded commit has no contract yet. The check finds no file, even one the implementer planted: the comparison is
// then the acceptance run's alone.
func TestAWebLeafWithNoAPIContractGetsNoneAndItsCheckNoFile(t *testing.T) {
	t.Parallel()
	plant := "mkdir -p .ygg-inputs/api_contract && echo planted > .ygg-inputs/api_contract/openapi.yaml"
	for name, c := range map[string]struct {
		consumes map[string][]string
		files    map[string]map[string]string
		want     string
	}{
		"no API leaf":     {nil, map[string]map[string]string{"repos/api": {"openapi.yaml": recordedContract}}, "None: this leaf consumes no leaf whose realm owns a contract"},
		"no contract yet": {map[string][]string{"repos/web": {"repos/api"}}, nil, "None: the leaf repos/api has no openapi.yaml at the commit"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			script := "steps:\n" + act("api", "echo ok > api.txt", implemented) + act("web", plant, implemented) +
				act("web-spec", "test ! -e .ygg-inputs/api_contract", noFindings)
			r := startRealms(t, realmsSetup{nodes: apiContractNodes, realms: contractRealms("test ! -e .ygg-inputs/api_contract"), script: script, sandbox: &sandboxfake.Sandbox{},
				leaves:   map[string]string{"repos/web": "midgard-react", "repos/api": "helheim-go"},
				consumes: c.consumes, leafFiles: c.files})
			if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
				t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
			}
			if prompt := promptOf(t, r, "web-1"); !strings.Contains(prompt, "## Input: api_contract\n\n"+c.want) {
				t.Errorf("the prompt lacks %q:\n%s", c.want, prompt)
			}
		})
	}
}
