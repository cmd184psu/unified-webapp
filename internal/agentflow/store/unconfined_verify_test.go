package store

import "testing"

func TestUnconfinedVerificationModel(t *testing.T) {
	for _, tc := range []struct {
		backend, model string
		want           bool
	}{
		{"claude", "claude-sonnet-5-5", true},
		{"codex", "gpt-6.1-terra", true},
		{"muse", "muse-spark-1.3-contributor", true},
		{"opencode-go", "opencode-go/muse-spark-1.3-contributor", true},
		{"grok", "grok-4.7", true},
		{"grok", "grok-4.7-other", false},
		{"codex", "gpt-6.2-sol", false},
		{"other", "grok-4.7", false},
		{"", "", false},
	} {
		if got := UnconfinedVerificationModel(tc.backend, tc.model); got != tc.want {
			t.Errorf("%s / %s: got %v, want %v", tc.backend, tc.model, got, tc.want)
		}
	}
}
