package store

import (
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/cluster"
)

func TestTheClusterIsRememberedAcrossARestart(t *testing.T) {
	s, path := openTemp(t)
	if err := s.UpsertPeer(ctx, Peer{Name: "box", BaseURL: "http://box", Enabled: true, PairedAt: 100}); err != nil {
		t.Fatal(err)
	}
	nodes, err := s.ClusterNodes(ctx)
	if err != nil || len(nodes) != 1 || nodes[0].Name != "box" || !nodes[0].Heard.Equal(time.Unix(100, 0)) {
		t.Fatalf("a node that has only been paired: %+v %v", nodes, err)
	}
	at := time.UnixMilli(5_000_000)
	said := cluster.Node{Name: "builder", Rank: 3, Holds: []string{"home-3"}, Met: map[string]time.Time{"mac": at},
		Homes: []cluster.Home{{Name: "home-3", Node: "builder", Changed: 7}}}
	if err := s.SaveClusterReport(ctx, "box", said, at); err != nil {
		t.Fatal(err)
	}
	self := cluster.Self{Name: "mac", Leads: at, Homes: []cluster.Home{
		{Name: "home-1", Node: "mac", Changed: 1, Holder: "mac", Given: 2},
		{Name: "home-3", Node: "builder", Changed: 7, Now: true, Forced: true},
	}}
	if err := s.SaveClusterSelf(ctx, self, at); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	nodes, err = s.ClusterNodes(ctx)
	if err != nil || len(nodes) != 1 || nodes[0].Name != "builder" || nodes[0].Rank != 3 || !nodes[0].Heard.Equal(at) ||
		!nodes[0].Met["mac"].Equal(at) || len(nodes[0].Homes) != 1 || nodes[0].Holds[0] != "home-3" {
		t.Fatalf("report: %+v %v", nodes, err)
	}
	homes, round, err := s.ClusterSelf(ctx)
	if err != nil || !round.Equal(at) || len(homes) != 2 || homes[0] != self.Homes[0] || homes[1] != self.Homes[1] {
		t.Fatalf("list: %+v %v %v", homes, round, err)
	}
}

func TestSeatsOfAHomeThatIsAway(t *testing.T) {
	s, _ := openTemp(t)
	defer s.Close()
	if err := s.SetSeatAway(ctx, "fb-2a", SeatLeaving); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSeatAway(ctx, "fb-2a", SeatAway); err != nil {
		t.Fatal(err)
	}
	away, err := s.SeatsAway(ctx)
	if err != nil || len(away) != 1 || away["fb-2a"] != SeatAway {
		t.Fatalf("%v %v", away, err)
	}
	if err := s.SeatIsBack(ctx, "fb-2a"); err != nil {
		t.Fatal(err)
	}
	if away, err = s.SeatsAway(ctx); err != nil || len(away) != 0 {
		t.Fatalf("%v %v", away, err)
	}
}
