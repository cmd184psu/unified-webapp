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

func TestASeatWhoseHomeIsAwayStaysOffAndComesBackAsItWas(t *testing.T) {
	s, _ := openTemp(t)
	defer s.Close()
	for _, name := range []string{"on", "off"} {
		if err := s.CreateBackend(ctx, "t", Backend{Name: name, APIType: "freebuff_seat", Slots: 1, Models: []BackendModel{{Model: name}}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RetireBackend(ctx, "t", "off"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"on", "off"} {
		if err := s.SeatLeaves(ctx, name); err != nil {
			t.Fatal(err)
		}
		if err := s.RetireBackend(ctx, "t", name); err != nil {
			t.Fatal(err)
		}
		if err := s.SeatLeaves(ctx, name); err != nil { // asked twice, it still knows what it was
			t.Fatal(err)
		}
		if err := s.EnableBackend(ctx, "t", name); err == nil {
			t.Errorf("%s was switched on while its home is away", name)
		}
	}
	if err := s.SeatIsAway(ctx, "on"); err != nil {
		t.Fatal(err)
	}
	away, err := s.SeatsAway(ctx)
	if err != nil || away["on"] != SeatAway || away["off"] != SeatLeaving {
		t.Fatalf("%v %v", away, err)
	}
	for name, off := range map[string]bool{"on": false, "off": true} {
		if err := s.SeatReturns(ctx, name); err != nil {
			t.Fatal(err)
		}
		if b, err := s.GetBackend(ctx, name); err != nil || b.Retired != off {
			t.Errorf("%s came back switched off: %v %v", name, b.Retired, err)
		}
	}
	if away, err = s.SeatsAway(ctx); err != nil || len(away) != 0 {
		t.Fatalf("%v %v", away, err)
	}
	if err := s.EnableBackend(ctx, "t", "off"); err != nil {
		t.Error(err)
	}
}

func TestOnlyNodesThatAnswerAndTakeWorkCountForChecks(t *testing.T) {
	s, _ := openTemp(t)
	now := time.Now()
	report := func(name string, checks int, draining bool, heard time.Time) {
		t.Helper()
		if err := s.UpsertPeer(ctx, Peer{Name: name, BaseURL: "http://" + name, Enabled: true, PairedAt: now.Unix()}); err != nil {
			t.Fatal(err)
		}
		if err := s.SaveClusterReport(ctx, name, cluster.Node{Name: name, Checks: checks, Draining: draining}, heard); err != nil {
			t.Fatal(err)
		}
	}
	report("one", 2, false, now)
	report("two", 3, false, now)
	report("stopping", 8, true, now)
	report("silent", 16, false, now.Add(-24*time.Hour))
	for on, want := range map[string]int{"off": 0, "on": 5} {
		if err := s.UpdateSettings(ctx, "t", map[string]string{"peers_enabled": on}); err != nil {
			t.Fatal(err)
		}
		if got, err := s.ChecksElsewhere(ctx, now); err != nil || got != want {
			t.Errorf("with the cluster %s: %d checks, %v, want %d", on, got, err, want)
		}
	}
}
