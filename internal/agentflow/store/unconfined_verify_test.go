package store

import (
	"context"
	"testing"
)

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

func TestUnconfinedVerificationGrantRevokedOnBackendChanges(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	b := Backend{Name: "grok", APIType: "grok", Slots: 1, Models: []BackendModel{{Model: "grok-4.7"}}}
	require := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	assertOff := func() {
		t.Helper()
		loaded, err := s.GetBackend(ctx, b.Name)
		require(err)
		if loaded.UnconfinedVerification {
			t.Fatal("earlier grant was restored without the owner")
		}
	}
	require(s.CreateBackend(ctx, "owner", b))
	require(s.SetUnconfinedVerification(ctx, "owner", b.Name, true))
	require(s.RetireBackend(ctx, "operator", b.Name))
	require(s.EnableBackend(ctx, "operator", b.Name))
	assertOff()
	require(s.SetUnconfinedVerification(ctx, "owner", b.Name, true))
	b.APIType = "muse"
	require(s.UpdateBackend(ctx, "operator", b))
	assertOff()
}
