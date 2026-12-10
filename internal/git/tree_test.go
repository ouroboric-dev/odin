package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// partialClone makes a blob:none clone, with no checkout, of a repo with one file, a.txt ("a\n"), and returns the
// clone's folder and the file's entry: its blob is not in the clone, so reading it would fetch.
func partialClone(t *testing.T) (string, Entry) {
	t.Helper()
	src := repo(t)
	for _, kv := range [][2]string{{"uploadpack.allowFilter", "true"}, {"uploadpack.allowAnySHA1InWant", "true"}} {
		if _, err := Run(ctx, src, "config", kv[0], kv[1]); err != nil {
			t.Fatal(err)
		}
	}
	clone := filepath.Join(t.TempDir(), "clone")
	if _, err := Run(ctx, t.TempDir(), "clone", "-q", "--filter=blob:none", "--no-checkout", "file://"+src, clone); err != nil {
		t.Fatal(err)
	}
	sha, err := Run(ctx, src, "rev-parse", "HEAD:a.txt")
	if err != nil {
		t.Fatal(err)
	}
	return clone, Entry{Mode: "100644", SHA: sha, Name: "a.txt", Size: 2}
}

// With the partial-clone check bypassed, the environment and the -c flags alone keep git from running a transport
// that the repo's own config names and allows, through Output (Tree) and PipeIn (ReadBlobs) both. The control, with
// no environment, shows the repo does run its command.
func TestAForeignReadRunsNoTransportEvenIfTheConfigAllowsOne(t *testing.T) {
	for name, c := range map[string]struct {
		env  []string
		runs bool
	}{
		"control: no environment": {nil, true},
		"both":                    {NoFetchEnv, false},
		"allow-list only":         {[]string{"GIT_ALLOW_PROTOCOL=" + NoTransport}, false},
		"no lazy fetch only":      {[]string{"GIT_NO_LAZY_FETCH=1"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			clone, e := partialClone(t)
			marker := filepath.Join(t.TempDir(), "ran")
			script := filepath.Join(t.TempDir(), "up.sh")
			write(t, script, "#!/bin/sh\ntouch "+marker+"\nexit 1\n")
			for _, kv := range [][2]string{{"protocol.ext.allow", "always"}, {"remote.origin.url", "ext::" + script}} {
				if _, err := Run(ctx, clone, "config", kv[0], kv[1]); err != nil {
					t.Fatal(err)
				}
			}
			f := Foreign{Repo{GitDir: filepath.Join(clone, ".git"), WorkTree: clone, Env: c.env}}
			bounded, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			if _, err := f.Tree(bounded, "HEAD", "", Limits{Files: 10, Bytes: 100}); err == nil {
				t.Error("Tree read a size it does not hold")
			}
			ran := false
			if _, err := os.Stat(marker); err == nil {
				ran = true
				if err := os.Remove(marker); err != nil {
					t.Fatal(err)
				}
			}
			if err := f.ReadBlobs(bounded, []Entry{e}, func(Entry, []byte) error { return nil }); err == nil {
				t.Error("ReadBlobs read a blob it does not hold")
			}
			_, err := os.Stat(marker)
			if bounded.Err() != nil {
				t.Fatal("a git call did not return: a transport was entered")
			}
			if c.runs && (!ran || err != nil) {
				t.Fatalf("control: the repo's command ran for Tree: %v, for ReadBlobs: %v; want both", ran, err == nil)
			}
			if !c.runs && (ran || err == nil) {
				t.Fatalf("a transport ran (Tree: %v, ReadBlobs: %v)", ran, err == nil)
			}
		})
	}
}

func TestOpenForeignRefusesAPartialCloneNamingTheKey(t *testing.T) {
	clone, _ := partialClone(t)
	_, err := OpenForeign(ctx, filepath.Join(clone, ".git"), clone)
	var pc *PartialCloneError
	if !errors.As(err, &pc) || !strings.HasPrefix(pc.Key, "remote.origin.") && pc.Key != "extensions.partialclone" {
		t.Fatalf("err = %v; want a *PartialCloneError naming the key", err)
	}
	dir := repo(t)
	for _, v := range []string{"false", "no", "off", "0"} {
		if _, err := Run(ctx, dir, "config", "remote.origin.promisor", v); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenForeign(ctx, filepath.Join(dir, ".git"), dir); err != nil {
			t.Errorf("promisor = %s: err = %v; want the repo opened", v, err)
		}
	}
}

func TestTreeRefusesWhatIsNotARegularFileAndHoldsTheLimits(t *testing.T) {
	dir := repo(t)
	write(t, filepath.Join(dir, "b.txt"), "bb\n")
	if err := os.Symlink("a.txt", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "b.txt"}, {"commit", "-q", "-m", "b"}, {"add", "link"}, {"commit", "-q", "-m", "link"}} {
		if _, err := Run(ctx, dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	f, err := OpenForeign(ctx, filepath.Join(dir, ".git"), dir)
	if err != nil {
		t.Fatal(err)
	}
	var me *ModeError
	if _, err := f.Tree(ctx, "HEAD", "", Limits{Files: 10, Bytes: 100}); !errors.As(err, &me) || me.Name != "link" || me.Mode != "120000" {
		t.Errorf("link: err = %v; want a *ModeError for link", err)
	}
	var le *LimitError
	if _, err := f.Tree(ctx, "HEAD~1", "", Limits{Files: 1, Bytes: 100}); !errors.As(err, &le) || le.Bytes || le.Limit != 1 {
		t.Errorf("files: err = %v; want a *LimitError of 1 file", err)
	}
	if _, err := f.Tree(ctx, "HEAD~1", "", Limits{Files: 10, Bytes: 4}); !errors.As(err, &le) || !le.Bytes {
		t.Errorf("bytes: err = %v; want a *LimitError of bytes", err)
	}
	entries, err := f.Tree(ctx, "HEAD~1", "", Limits{Files: 2, Bytes: 5})
	if err != nil || len(entries) != 2 {
		t.Fatalf("at the limits: %v, %v", entries, err)
	}
	var got []string
	if err := f.ReadBlobs(ctx, entries, func(e Entry, b []byte) error { got = append(got, e.Name+"="+string(b)); return nil }); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "a.txt=a\n,b.txt=bb\n" {
		t.Errorf("read %q", got)
	}
	if _, err := f.Tree(ctx, "--output=x", "", Limits{Files: 2, Bytes: 5}); err == nil {
		t.Error("a revision that starts with a dash was passed to git")
	}
	bad := entries[0]
	bad.Size = 3
	if err := f.ReadBlobs(ctx, []Entry{bad}, func(Entry, []byte) error { return nil }); err == nil || !strings.Contains(err.Error(), "a.txt") {
		t.Errorf("a header that differs from the entry: err = %v; want a refusal naming a.txt", err)
	}
}
