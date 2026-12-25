package store

import (
	"strings"
	"testing"
)

// A role that still has its old list of backends is shared like any other, also while its providers are off.
func TestTheOldListOfARoleIsShared(t *testing.T) {
	mac, box := rolePools(t), rolePools(t)
	ctx := t.Context()
	must(t, mac.SetRoleSources(ctx, "t", "worker", []string{SeatPool}))
	must(t, mac.SetRoleCandidates(ctx, "t", "global", "", "reviewer", []CandidateRef{{"key2", "beam"}, {"key1", "beam"}, {"1a", "1a"}, {"1b", "1b"}}))
	first, err := mac.SharedSettings(ctx)
	must(t, err)
	must(t, mac.RetireBackend(ctx, "t", "key1"))
	must(t, mac.RetireBackend(ctx, "t", "key2"))
	off, err := mac.SharedSettings(ctx)
	must(t, err)
	if off[roleSourcesKey] != first[roleSourcesKey] {
		t.Errorf("what is shared changed with a provider that is off: %s, before %s", off[roleSourcesKey], first[roleSourcesKey])
	}
	_, err = box.SetSharedSettings(ctx, "node mac", first)
	must(t, err)
	snap, err := box.Snapshot(ctx)
	must(t, err)
	if got := strings.Join(snap.RoleSources("reviewer"), ", "); got != "beam, "+SeatPool {
		t.Errorf("the other node has %q as reviewer", got)
	}
	if got := strings.Join(snap.RoleSources("worker"), ", "); got != SeatPool {
		t.Errorf("the other node has %q as worker", got)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
