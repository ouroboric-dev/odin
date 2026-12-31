package metrics

import "testing"

// A ledger line from before endpoints does not say whether its session was paid or local: its agent and model do.
func TestAnOlderLinePaidAndLocal(t *testing.T) {
	for _, tc := range []struct {
		agent, model string
		paid, local  bool
	}{
		{"claude-code", "opus", false, false},
		{"scripted", "none", false, false},
		{"opencode", "openrouter/qwen/qwen3.8-27b", true, false},
		{"pi", "openrouter/qwen/qwen3.8-27b", true, false},
		{"opencode", "local/qwen", false, true},
		{"pi", "local/qwen3.8-27b_q4", false, true},
		{"an-agent-nobody-knows", "x", true, false},
		// Not a name that a local model could have, so it was never one.
		{"opencode", "local/", true, false},
		{"opencode", "local/Qwen", true, false},
		{"opencode", "local/a/b", true, false},
	} {
		if got := olderLocal(tc.model); got != tc.local {
			t.Errorf("olderLocal(%q) = %v, want %v", tc.model, got, tc.local)
		}
		if got := olderPaid(tc.agent, tc.model); got != tc.paid {
			t.Errorf("olderPaid(%q, %q) = %v, want %v", tc.agent, tc.model, got, tc.paid)
		}
	}
}
