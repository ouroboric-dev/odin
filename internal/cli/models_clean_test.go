package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// withDownload adds a download of the given files to the list's model.
func (l *lifeFixture) withDownload(t *testing.T, files string) {
	t.Helper()
	b, err := os.ReadFile(l.list)
	if err != nil {
		t.Fatal(err)
	}
	s := strings.Replace(string(b), "    file: model.gguf\n", "    file: model.gguf\n    download:\n      repo: acme/qwen\n      files: "+files+"\n", 1)
	if err := os.WriteFile(l.list, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (l *lifeFixture) write(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// serial: the fixture sets the environment (its stderr and stdout are one buffer).
func TestModelsCleanDecidesThenChanges(t *testing.T) {
	t.Run("another container on the network refuses and changes nothing", func(t *testing.T) {
		l := newLifeFixture(t)
		l.touch(t, "name", "ygg-models\nrun-1\n")
		l.touch(t, "running", "true\n")
		l.touch(t, "net", "")
		l.touch(t, "image", "")
		code, out := l.run("clean")
		if code != ExitFailed {
			t.Fatalf("exit %d: %s", code, out)
		}
		errText := l.out.String()
		if !strings.Contains(errText, "other containers are on the network ygg-models, so nothing was removed: run-1 - let their runs end") {
			t.Errorf("stderr: %s", errText)
		}
		for _, bad := range []string{"stop ", "rm ", "image rm", "network rm"} {
			if strings.Contains(l.calls(), bad) {
				t.Errorf("a %q call:\n%s", bad, l.calls())
			}
		}
	})
	t.Run("without flags it removes the container, network and image and keeps the rest", func(t *testing.T) {
		l := newLifeFixture(t)
		l.runContainer(t)
		l.touch(t, "net", "")
		l.touch(t, "image", "")
		l.write(t, filepath.Join(l.state, "preset.ini"))
		l.write(t, filepath.Join(l.weights, "model.gguf"))
		l.withDownload(t, "[model.gguf]")
		code, out := l.run("clean")
		if code != ExitDone {
			t.Fatalf("exit %d: %s %s", code, out, l.out.String())
		}
		for _, want := range []string{"container ygg-models: removed\n", "network ygg-models: removed\n", "image "} {
			if !strings.Contains(out, want) {
				t.Errorf("no %q in:\n%s", want, out)
			}
		}
		if !strings.Contains(out, ": removed\n") || strings.Contains(out, "not there") {
			t.Errorf("output:\n%s", out)
		}
		c := l.calls()
		for _, want := range []string{"stop -t 30 ygg-models", "rm -f ygg-models", "network rm ygg-models", "image rm "} {
			if !strings.Contains(c, want) {
				t.Errorf("no %q call:\n%s", want, c)
			}
		}
		if !exists(filepath.Join(l.state, "preset.ini")) || !exists(filepath.Join(l.weights, "model.gguf")) || !exists(l.list) {
			t.Error("the state, the weights or the list was removed")
		}
	})
	t.Run("what is not there says not there and calls no removal", func(t *testing.T) {
		l := newLifeFixture(t)
		code, out := l.run("clean")
		want := "container ygg-models: not there\nnetwork ygg-models: not there\n"
		if code != ExitDone || !strings.HasPrefix(out, want) || strings.Count(out, "not there") != 3 {
			t.Fatalf("exit %d:\n%s", code, out)
		}
		if c := l.calls(); strings.Contains(c, "rm ") {
			t.Errorf("a removal:\n%s", c)
		}
	})
	t.Run("--state removes the four files and keeps the folder", func(t *testing.T) {
		l := newLifeFixture(t)
		for _, f := range []string{"preset.ini", "allowed", "preset.ini.tmp", "allowed.tmp", "other"} {
			l.write(t, filepath.Join(l.state, f))
		}
		code, out := l.run("clean", "--state")
		if code != ExitDone || !strings.Contains(out, "state: removed 4 files from "+l.state+" (the folder stays)\n") {
			t.Fatalf("exit %d:\n%s", code, out)
		}
		if exists(filepath.Join(l.state, "preset.ini")) || exists(filepath.Join(l.state, "allowed.tmp")) || !exists(filepath.Join(l.state, "other")) {
			t.Error("wrong files removed")
		}
	})
	t.Run("--weights deletes the downloads and the Hugging Face state only", func(t *testing.T) {
		l := newLifeFixture(t)
		l.withDownload(t, "[model.gguf, sub/extra.bin, gone.bin, dir]")
		l.write(t, filepath.Join(l.weights, "model.gguf"))
		l.write(t, filepath.Join(l.weights, "sub", "extra.bin"))
		l.write(t, filepath.Join(l.weights, "keep.gguf"))
		l.write(t, filepath.Join(l.weights, "dir", "inner"))
		l.write(t, filepath.Join(l.weights, ".cache", "huggingface", "token"))
		l.write(t, filepath.Join(l.weights, ".cache", "other"))
		code, out := l.run("clean", "--weights")
		if code != ExitDone {
			t.Fatalf("exit %d: %s", code, l.out.String())
		}
		for _, want := range []string{"deleted " + filepath.Join(l.weights, "model.gguf") + "\n", "weights: gone.bin: not there\n",
			"weights: " + filepath.Join(l.weights, "dir") + " is a folder; left as it is\n",
			"deleted " + filepath.Join(l.weights, ".cache", "huggingface") + " (hf download's state)\n"} {
			if !strings.Contains(out, want) {
				t.Errorf("no %q in:\n%s", want, out)
			}
		}
		for _, gone := range []string{"model.gguf", "sub/extra.bin", ".cache/huggingface"} {
			if exists(filepath.Join(l.weights, gone)) {
				t.Errorf("%s is left", gone)
			}
		}
		for _, kept := range []string{"keep.gguf", "dir/inner", ".cache/other"} {
			if !exists(filepath.Join(l.weights, kept)) {
				t.Errorf("%s was removed", kept)
			}
		}
	})
	t.Run("--weights with no download says so", func(t *testing.T) {
		l := newLifeFixture(t)
		_, out := l.run("clean", "--weights")
		if !strings.Contains(out, "weights: the list downloads no file; nothing deleted\n") {
			t.Errorf("output:\n%s", out)
		}
	})
	t.Run("--weights refuses a path that is not plain, touching nothing", func(t *testing.T) {
		for _, bad := range []string{"../x", "a/../b", ".hidden", "a b"} {
			l := newLifeFixture(t)
			l.withDownload(t, `["model.gguf", "`+bad+`"]`)
			l.runContainer(t)
			l.write(t, filepath.Join(l.weights, "model.gguf"))
			code, out := l.run("clean", "--weights", "--state")
			if code != ExitRefused || !exists(filepath.Join(l.weights, "model.gguf")) || strings.Contains(l.calls(), "rm ") {
				t.Errorf("%q: exit %d, out %q, calls:\n%s", bad, code, out, l.calls())
			}
		}
	})
	t.Run("--weights refuses a symlinked .cache or .cache/huggingface, touching nothing", func(t *testing.T) {
		for _, deep := range []bool{false, true} {
			l := newLifeFixture(t)
			l.withDownload(t, "[model.gguf]")
			l.runContainer(t)
			l.write(t, filepath.Join(l.weights, "model.gguf"))
			target := t.TempDir()
			link := filepath.Join(l.weights, ".cache")
			if deep {
				if err := os.MkdirAll(link, 0o755); err != nil {
					t.Fatal(err)
				}
				link = filepath.Join(link, "huggingface")
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			code, out := l.run("clean", "--weights")
			if code != ExitFailed || !strings.Contains(l.out.String(), link+" is a symlink") ||
				!exists(filepath.Join(l.weights, "model.gguf")) || strings.Contains(l.calls(), "rm ") {
				t.Errorf("deep %v: exit %d, out %q, err %s", deep, code, out, l.out.String())
			}
		}
	})
}
