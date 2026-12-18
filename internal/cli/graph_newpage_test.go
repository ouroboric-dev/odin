package cli

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/runview/runviewtest"
)

// --new-page switches the graph editor to the new run view (internal/graphserve/runpage); without it the old page is
// served, so a run of the command that does not name the flag is as before.
func TestGraphNewPageFlag(t *testing.T) {
	t.Parallel()
	gate := runviewtest.Gate(t)
	without := graphConfig(t, false)
	for name, c := range map[string]struct {
		extra []string
		title string
	}{
		"no flag":  {nil, "<title>Graph editor</title>"},
		"new page": {[]string{"--new-page"}, "<title>Ouroboric</title>"},
	} {
		args := append([]string{"graph", "--config", without, "--project", gate.Project}, c.extra...)
		address, stop := graphServing(t, args...)
		res, err := http.Get(address)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if !strings.Contains(string(body), c.title) {
			t.Errorf("%s: the page lacks %s: %.200s", name, c.title, body)
		}
		if code, printed := stop(); code != ExitDone {
			t.Errorf("%s: exit %d:\n%s", name, code, printed)
		}
	}
}
