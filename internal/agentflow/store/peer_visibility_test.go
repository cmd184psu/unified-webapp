package store

import (
	"path/filepath"
	"testing"
)

func TestPeerProjectGrantSurvivesUpgradeAndReopen(t *testing.T) {
	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "agentflow.db")
	prev, err := openWith(dbPath, migrations[:56])
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = prev.Close() }()
	if err := prev.CreateProject(ctx, "fixture", Project{Slug: "shared", RepoPath: mkRepo(t), ModelScope: "local"}); err != nil {
		t.Fatal(err)
	}
	if err := prev.UpsertPeer(ctx, Peer{Name: "builder", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := prev.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	assertAllowed := func(want bool) {
		t.Helper()
		got, err := st.PeerProjectAllowed(ctx, "builder", "shared")
		if err != nil || got != want {
			t.Fatalf("grant = %v, %v; want %v", got, err, want)
		}
	}
	assertAllowed(false)
	for range 2 {
		if err := st.SetPeerProjectAccess(ctx, "operator", "builder", "shared", true); err != nil {
			t.Fatal(err)
		}
	}
	events, err := st.ListEvents(ctx, "peer", "builder", 10)
	if err != nil || len(events) != 1 || events[0].Action != "peer.project_access" {
		t.Fatalf("grant audit: %v, %v", events, err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	assertAllowed(true)
	if err := st.DeletePeer(ctx, "builder"); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertPeer(ctx, Peer{Name: "builder", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	assertAllowed(false)
}
