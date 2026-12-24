package store

import "testing"

// A paired node may see every project for as long as it is switched on.
func TestAPairedNodeMaySeeEveryProject(t *testing.T) {
	ctx := t.Context()
	st, _ := openTemp(t)
	if err := st.CreateProject(ctx, "t", Project{Slug: "shared", RepoPath: mkRepo(t), ModelScope: "local"}); err != nil {
		t.Fatal(err)
	}
	may := func(when, project string, want bool) {
		t.Helper()
		seen, err := st.PeerProjectAllowed(ctx, "builder", project)
		taken, err2 := st.PeerTransferAllowed(ctx, "builder", project)
		all, err3 := st.PeerProjects(ctx, "builder")
		if err != nil || err2 != nil || err3 != nil || seen != want || taken != want || want != (len(all) == 1) && project == "shared" {
			t.Errorf("%s: sees %s %v, takes it %v, list %v; want %v (%v %v %v)", when, project, seen, taken, all, want, err, err2, err3)
		}
	}
	may("not paired", "shared", false)
	if err := st.UpsertPeer(ctx, Peer{Name: "builder", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	may("paired", "shared", true)
	may("paired", "no-such-project", false)
	if err := st.UpsertPeer(ctx, Peer{Name: "builder"}); err != nil {
		t.Fatal(err)
	}
	may("switched off", "shared", false)
	if err := st.DeletePeer(ctx, "builder"); err != nil {
		t.Fatal(err)
	}
	may("removed", "shared", false)
}
