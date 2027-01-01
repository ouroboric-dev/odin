package metrics

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/ouroboric-dev/gungnir"
)

// LedgerLine is one line of a ledger file: the event it decodes to, and the top-level keys the object carries.
type LedgerLine struct {
	Event gungnir.Event
	Keys  map[string]bool
}

// ReadLedgerFile reads the ledger file at path, wherever it is. It does not check the hash chain. A line that is
// not a JSON object, or that does not decode to an event, is skipped; an error means the file could not be read.
func ReadLedgerFile(path string) ([]LedgerLine, error) {
	f, err := os.Open(path) //nolint:gosec // the operator names the ledger file on purpose
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), maxLine)
	var out []LedgerLine
	for sc.Scan() {
		var obj map[string]json.RawMessage
		if json.Unmarshal(sc.Bytes(), &obj) != nil || obj == nil {
			continue
		}
		var e gungnir.Event
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		keys := make(map[string]bool, len(obj))
		for k := range obj {
			keys[k] = true
		}
		out = append(out, LedgerLine{Event: e, Keys: keys})
	}
	return out, sc.Err()
}

// WriteCost writes the two ygg-cost lines of a ledger's session lines: a line that carries a usage key and is not
// one of the run's own totals (run_finished, run_paused, run_failed), which repeat the sessions. The small requests are in
// the sums and are no session.
func WriteCost(w io.Writer, lines []LedgerLine) {
	var n int
	var in, out, cache, turns int64
	var cost, small float64
	var estimated bool
	for _, l := range lines {
		switch l.Event.Name {
		case gungnir.EventRunFinished, gungnir.EventRunPaused, gungnir.EventRunFailed:
			continue
		}
		if !l.Keys["gen_ai.usage.input_tokens"] && !l.Keys["gen_ai.usage.output_tokens"] && !l.Keys["ygg.usage.turns"] && !l.Keys["ygg.usage.cost_usd"] {
			continue
		}
		if l.Event.Name == gungnir.EventSmallRequest {
			small += l.Event.CostUSD
		} else {
			n++
		}
		in += l.Event.InputTokens
		out += l.Event.OutputTokens
		cache += l.Event.CacheReadTokens
		turns += l.Event.Turns
		cost += l.Event.CostUSD
		estimated = estimated || l.Event.CostEstimated
	}
	tell(w, "ygg-cost: %d session line(s): %d tokens in, %d out, %d cache read, %d turns\n", n, in, out, cache, turns)
	suffix := ""
	if estimated {
		suffix = " (at least one session's cost is an estimate)"
	}
	if small > 0 {
		suffix += fmt.Sprintf("; $%.4f of it for small requests", small)
	}
	tell(w, "ygg-cost: cost $%.4f%s\n", cost, suffix)
}
