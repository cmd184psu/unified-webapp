package store

import (
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/cluster"
)

func TestTheClusterSettings(t *testing.T) {
	s, _ := openTemp(t)
	defer s.Close()
	set, err := s.GetSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := cluster.Waits{Silence: 3 * time.Minute, Grace: 4 * time.Hour, Release: 4*time.Hour + 10*time.Minute}
	if set.ClusterWaits != want || set.NodeRank != 0 {
		t.Fatalf("at first: %+v, rank %d", set.ClusterWaits, set.NodeRank)
	}
	change := map[string]string{"node_rank": "7", "node_silence": "10s", "home_grace": "1m", "home_release": "2m"}
	if err := s.UpdateSettings(ctx, "t", change); err != nil {
		t.Fatal(err)
	}
	if set, err = s.GetSettings(ctx); err != nil {
		t.Fatal(err)
	}
	want = cluster.Waits{Silence: 10 * time.Second, Grace: time.Minute, Release: 2 * time.Minute}
	if set.ClusterWaits != want || set.NodeRank != 7 {
		t.Fatalf("changed: %+v, rank %d", set.ClusterWaits, set.NodeRank)
	}
}

// A node must have given its homes up before the master may hand them to another.
func TestTheClusterWaitsMustBeInOrder(t *testing.T) {
	s, _ := openTemp(t)
	defer s.Close()
	for name, change := range map[string]map[string]string{
		"release before grace is over": {"home_release": "3h"},
		"grace shorter than silence":   {"node_silence": "5h"},
		"no wait at all":               {"node_silence": "0s"},
		"not a duration":               {"home_grace": "soon"},
		"a rank that is no number":     {"node_rank": "first"},
	} {
		if err := s.UpdateSettings(ctx, "t", change); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
