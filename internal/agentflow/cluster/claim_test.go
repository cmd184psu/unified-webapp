package cluster

import (
	"testing"
	"time"
)

func TestANodeWithoutAFreeSeatTakesAnIdleHome(t *testing.T) {
	list := []Home{{Name: "home-1", Node: "mac", Holder: "mac"}, {Name: "home-2", Node: "mac", Holder: "mac"}}
	mac, box := heard("mac", 9, 0, "home-1", "home-2"), heard("box", 1, 0)
	mac.Idle = []string{"home-2"}
	quiet, closed := mac, mac
	quiet.Heard = noon.Add(-time.Hour)
	closed.Heard, closed.Holds, closed.Closed = quiet.Heard, nil, true
	pinned := append([]Home{}, list...)
	pinned[1].Pinned = true
	coming := append([]Home{{Name: "home-0", Node: "box", Holder: "mac"}}, list...)
	cases := []struct {
		what   string
		homes  []Home
		mac    Node
		usable []string
		want   string
	}{
		{"the idle one, not the busy one", list, mac, []string{"home-1", "home-2"}, "home-2"},
		{"the owner chose its node", pinned, mac, []string{"home-1", "home-2"}, ""},
		{"not signed in here", list, mac, []string{"home-1"}, ""},
		{"another is on its way already", coming, mac, []string{"home-2"}, ""},
		{"its node is silent", list, quiet, []string{"home-2"}, ""},
		{"its node was shut down in order", LeftBy(list, "mac", noon), closed, []string{"home-2"}, "home-2"},
	}
	for _, c := range cases {
		if got := Claim("box", c.homes, []Node{c.mac, box}, c.usable, noon, waits); got != c.want {
			t.Errorf("%s: took %q, want %q", c.what, got, c.want)
		}
	}
}

// builder is switched off and held no home, so nobody waits for it (UNIFIED-259).
func TestAMoveDoesNotWaitForANodeThatHasNothingToDoWithIt(t *testing.T) {
	list := []Home{{Name: "home-3", Node: "rocky", Changed: 5, Holder: "mac"}}
	mac := heard("mac", 9, 0)
	mac.Homes = list
	nodes := []Node{mac, heard("rocky", 5, 0), heard("builder", 1, time.Hour)}
	if h := one(t, Holders(list, nodes, noon.Add(-time.Hour), noon, waits), "home-3"); h.Holder != "rocky" {
		t.Errorf("rocky waits for builder: %+v", h)
	}
}

func TestTheHomesOfANodeThatWasShutDownAreFree(t *testing.T) {
	list, _ := Move(LeftBy([]Home{{Name: "home-3", Node: "rocky", Holder: "rocky"}}, "rocky", noon), "home-3", "mac", Moving{}, noon)
	rocky := heard("rocky", 5, time.Hour)
	rocky.Closed = true
	if h := one(t, Holders(list, []Node{heard("mac", 9, 0), rocky}, noon.Add(-time.Hour), noon, waits), "home-3"); h.Holder != "mac" {
		t.Errorf("mac waits for a node that said it was going: %+v", h)
	}
}
