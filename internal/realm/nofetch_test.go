package realm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// tg runs the test's own git in dir, with no global config, and returns its trimmed output.
func tg(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@localhost", "-c", "commit.gpgsign=false", "-c", "protocol.file.allow=always"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// partialRealm makes a blob:none clone of a realm repo whose work tree is clean but whose blobs are not in its
// object store: the index is made from ls-tree's list (which needs no blob; read-tree would fetch them) and the
// files are written by hand, so nothing is fetched while the test sets it up. git status finds the folder clean by
// hashing the files, and any git call that needs a blob, such as ls-tree -l, fetches it from the clone's remote.
func partialRealm(t *testing.T) string {
	t.Helper()
	src := filepath.Join(t.TempDir(), "src")
	fixture(t, src, "midgard-react", "0.1.0")
	tg(t, src, "init", "-q")
	tg(t, src, "config", "uploadpack.allowFilter", "true")
	tg(t, src, "config", "uploadpack.allowAnySHA1InWant", "true")
	tg(t, src, "add", "-A")
	tg(t, src, "commit", "-q", "-m", "realm")
	clone := filepath.Join(t.TempDir(), "midgard-react")
	tg(t, t.TempDir(), "clone", "-q", "--filter=blob:none", "--no-checkout", "file://"+src, clone)
	cmd := exec.Command("git", "update-index", "-z", "--index-info")
	cmd.Dir = clone
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_NO_LAZY_FETCH=1")
	cmd.Stdin = strings.NewReader(tg(t, clone, "ls-tree", "-r", "-z", "HEAD"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git update-index: %v: %s", err, out)
	}
	fixture(t, clone, "midgard-react", "0.1.0")
	return clone
}

// realmWithin runs f and fails the test if it takes longer than d: a transport that waits for input must be
// refused, not entered.
func realmWithin(t *testing.T, d time.Duration, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatal("a git call did not return: a transport was entered")
	}
}

// A realm repo's own .git/config can make it a partial clone whose remote runs a command of the repo's choosing
// when git needs an object it lacks (uploadpack, or an ext:: or fd:: URL the config allows). Taking the realm's
// hash must run none of them, and the realm is refused, naming the folder and the key that makes it a partial clone.
func TestARealmReadRunsNoFetch(t *testing.T) {
	for name, set := range map[string]func(t *testing.T, clone, script string){
		"uploadpack": func(t *testing.T, clone, script string) {
			tg(t, clone, "config", "remote.origin.uploadpack", script)
		},
		"ext": func(t *testing.T, clone, script string) {
			tg(t, clone, "config", "protocol.ext.allow", "always")
			tg(t, clone, "config", "remote.origin.url", "ext::"+script)
		},
		"fd": func(t *testing.T, clone, script string) {
			tg(t, clone, "config", "protocol.fd.allow", "always")
			tg(t, clone, "config", "remote.origin.url", "fd::0")
		},
	} {
		t.Run(name, func(t *testing.T) {
			clone := partialRealm(t)
			marker := filepath.Join(t.TempDir(), "ran")
			script := filepath.Join(t.TempDir(), "up.sh")
			write(t, filepath.Dir(script), filepath.Base(script), "#!/bin/sh\ntouch "+marker+"\nexit 1\n", 0o755)
			set(t, clone, script)
			realmWithin(t, 20*time.Second, func() {
				got, err := Hash(clone)
				if err == nil || !strings.Contains(err.Error(), clone) || !strings.Contains(err.Error(), "remote.origin.promisor") {
					t.Errorf("Hash() = %q, %v; want a refusal naming the folder and remote.origin.promisor", got, err)
				}
			})
			if _, err := os.Stat(marker); err == nil {
				t.Fatal("a command from the realm repo's config ran")
			}
		})
	}
}

// The refusal names each key that makes a repo a partial clone, for a realm at the top of its repo and for one
// in a folder of it.
func TestAPartialCloneRealmIsRefusedNamingTheKey(t *testing.T) {
	for key, val := range map[string]string{"extensions.partialclone": "origin", "remote.origin.promisor": "true", "remote.origin.partialclonefilter": "blob:none"} {
		t.Run(key, func(t *testing.T) {
			top := filepath.Join(t.TempDir(), "repo")
			gitRealm(t, top)
			tg(t, top, "config", "--add", key, val)
			if key == "extensions.partialclone" {
				tg(t, top, "config", "core.repositoryformatversion", "1")
			}
			if got, err := Hash(top); err == nil || !strings.Contains(err.Error(), top) || !strings.Contains(err.Error(), key) {
				t.Errorf("Hash(top) = %q, %v; want a refusal naming the folder and %s", got, err, key)
			}
			sub := filepath.Join(top, "prompts")
			if got, err := Hash(sub); err == nil || !strings.Contains(err.Error(), sub) || !strings.Contains(err.Error(), key) {
				t.Errorf("Hash(sub) = %q, %v; want a refusal naming the folder and %s", got, err, key)
			}
		})
	}
}
