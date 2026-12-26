package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// serial: sets the environment.
func TestDoctorCountsCopies(t *testing.T) {
	h := newHostFixture(t, "true")
	p := rmProject(t, "slotbook")
	rmWrite(t, filepath.Join(p, "umbrella.yaml"), "root: true\n")
	records := func(dir, id, ledger string) {
		t.Helper()
		rmWrite(t, filepath.Join(run.Dir(dir, id), "run.json"), `{"schema":"ygg.run/v3","id":"`+id+`","status":"done"}`)
		rmWrite(t, filepath.Join(run.Dir(dir, id), "ledger.jsonl"), ledger)
	}
	for _, id := range []string{rmA, rmB, rmC} {
		dir := copied(t, h.work, p, id)
		records(dir, id, "")
		if err := os.Truncate(filepath.Join(dir, "README.md"), 1_500_000); err != nil {
			t.Fatal(err)
		}
	}
	half := runcopy.Root(h.work, "20261220-100000-aaaaaa")
	if err := os.MkdirAll(filepath.Join(half, "slotbook"), 0o755); err != nil {
		t.Fatal(err)
	}
	rmWrite(t, filepath.Join(half, runcopy.Making), `{"version":1,"run":"20261220-100000-aaaaaa","project":"/p","name":"slotbook"}`)
	unbegun := runcopy.Root(h.work, "20261220-110000-bbbbbb")
	empty := copied(t, h.work, p, filepath.Base(unbegun))
	if err := os.Remove(filepath.Join(empty, "README.md")); err != nil {
		t.Fatal(err)
	}
	gitIn(t, empty, "init", "-q")
	push := filepath.Join(h.work, "push", "it's here")
	rmWrite(t, filepath.Join(push, "HEAD"), "")
	killed := filepath.Join(h.work, "push", "20261220-130000-dddddd-123456789")
	rmWrite(t, filepath.Join(killed, "HEAD"), "")
	own := runcopy.Root(h.work, "my notes") // a person's, whatever holds it
	rmWrite(t, filepath.Join(own, "file"), "")
	damaged := runcopy.Root(h.work, "20261220-120000-cccccc")
	records(filepath.Join(damaged, "slotbook"), filepath.Base(damaged), "")

	at := func(age time.Duration) string {
		t.Helper()
		then := time.Now().Add(-age)
		for _, dir := range []string{half, unbegun, damaged, push, killed, own} {
			if err := filepath.WalkDir(dir, func(p string, _ os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				return os.Chtimes(p, then, then)
			}); err != nil {
				t.Fatal(err)
			}
		}
		before := rmTree(t, filepath.Join(h.work, "runs"), filepath.Join(h.work, "push"))
		code, out := h.host(t, "--config", h.config)
		if code != ExitDone {
			t.Errorf("exit %d:\n%s", code, out)
		}
		if !regexp.MustCompile(`(?m)^OK    host copies: 3, 4\.5 MB\b.*ygg run rm`).MatchString(out) {
			t.Errorf("no line of 3 copies and 4.5 MB in:\n%s", out)
		}
		rmSame(t, "doctor", before, rmTree(t, filepath.Join(h.work, "runs"), filepath.Join(h.work, "push")))
		return out
	}
	commands := []string{"\nfix: rm -r " + half + "\n", "\nfix: rm -r " + unbegun + "\n", "\nfix: rm -r " + killed + "\n"}
	old := at(48 * time.Hour)
	wants(t, "after two days", old, append(commands, "WARN  host copies: "+push)...)
	if n := strings.Count(old, "rm -r "); n != 3 || strings.Contains(old, "my notes") {
		t.Errorf("%d commands that remove a folder, want 3, of folders that are certainly ygg's:\n%s", n, old)
	}
	fresh := at(time.Minute)
	for _, c := range append(commands, "rm -r", push) {
		if strings.Contains(fresh, c) {
			t.Errorf("a folder that changed a minute ago is named, with %q:\n%s", c, fresh)
		}
	}
	for _, out := range []string{old, fresh} {
		wants(t, "of the damaged one", out, "WARN  host copies: "+damaged, "damaged")
		if strings.Contains(out, "rm -r "+damaged) {
			t.Errorf("a command that removes a damaged copy:\n%s", out)
		}
	}

	// The project's section reads the ledger of each run of the project.
	placed := "20261221-100000-dddddd"
	records(p, placed, "")
	records(filepath.Join(runcopy.Root(h.work, rmB), "slotbook"), rmB, "{}\n")
	other := rmProject(t, "gallery")
	records(copied(t, h.work, other, rmD), rmD, "{}\n")
	rmWrite(t, filepath.Join(damaged, runcopy.File), "{")
	h.out.Reset()
	h.cmd.doctor([]string{"--project", p, "--config", h.config})
	out := h.out.String()
	wants(t, "the project's section", out, "run "+placed+":", "run "+rmA+":", "ERROR run "+rmB+": ledger: ", "run "+rmC+":",
		"WARN  copies: ", filepath.Join(damaged, runcopy.File))
	if strings.Contains(out, rmD) {
		t.Errorf("the project's section names a run of another project:\n%s", out)
	}
}
