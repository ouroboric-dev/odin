package cli

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/runview/runviewtest"
)

// ygg graph serves the run view and has no flag for another page: the old page is gone, and --new-page is refused.
func TestGraphServesTheRunView(t *testing.T) {
	t.Parallel()
	gate := runviewtest.Gate(t)
	config := graphConfig(t, false)
	address, stop := graphServing(t, "graph", "--config", config, "--project", gate.Project)
	res, err := http.Get(address) //nolint:gosec // address is the test server this test just started on a local port
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.Contains(string(body), "<title>Ouroboric</title>") {
		t.Errorf("the page is not the run view: %.200s", body)
	}
	if code, printed := stop(); code != ExitDone {
		t.Errorf("exit %d:\n%s", code, printed)
	}
}

func TestGraphRefusesTheRetiredFlag(t *testing.T) {
	t.Parallel()
	gate := runviewtest.Gate(t)
	var out, errb strings.Builder
	code := Main(context.Background(), []string{"graph", "--new-page", "--config", graphConfig(t, false), "--project", gate.Project}, &out, &errb)
	if code != ExitRefused {
		t.Errorf("exit %d, want %d (refused)", code, ExitRefused)
	}
}
