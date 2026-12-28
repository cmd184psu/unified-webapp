package api

import (
	"context"
	"path/filepath"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A seat nobody chose a folder for starts in one of its own, not in "/" or in a folder it shares.
func TestASeatStartsInAFolderOfItsOwn(t *testing.T) {
	sm, fake := seatHomeTestManager(t, `{"p1":{"home":"home-1"}}`)
	root := sm.seatHomesRootForTest(t)
	chosen := t.TempDir()
	for name, folder := range map[string]string{"fb-1": "/", "fb-2": "", "fb-3": chosen} {
		seat := store.Seat{Callsign: name, Provider: "p", Command: []string{"/bin/sleep", "30"}, Workdir: folder,
			Backend: "b-" + name, Profile: "p1", Session: name, DesiredState: "running"}
		if _, err := sm.Create(context.Background(), "local", seat); err != nil {
			t.Fatal(err)
		}
	}
	start := filepath.Join(root, "homes", "home-1", "start")
	for name, want := range map[string]string{"fb-1": filepath.Join(start, "fb-1"), "fb-2": filepath.Join(start, "fb-2"), "fb-3": chosen} {
		if got := fake.Created[name].Dir; got != want {
			t.Errorf("%s starts in %q, want %q", name, got, want)
		}
	}
}
