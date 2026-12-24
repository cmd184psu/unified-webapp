package cluster

import (
	"slices"
	"testing"
	"time"
)

var (
	noon  = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	waits = Waits{Silence: 3 * time.Minute, Grace: 4 * time.Hour, Release: 4*time.Hour + 10*time.Minute}
)

func heard(name string, rank int, ago time.Duration, holds ...string) Node {
	return Node{Name: name, Rank: rank, Heard: noon.Add(-ago), Holds: holds}
}

func TestTheHighestRankThatAnswersLeads(t *testing.T) {
	cases := []struct {
		what  string
		nodes []Node
		want  string
	}{
		{"alone", []Node{heard("mac", 0, 0)}, "mac"},
		{"highest rank", []Node{heard("mac", 5, 0), heard("builder", 9, time.Minute)}, "builder"},
		{"the highest is silent", []Node{heard("mac", 5, 0), heard("builder", 9, time.Hour)}, "mac"},
		{"same rank goes by name", []Node{heard("mac", 1, 0), heard("builder", 1, 0)}, "builder"},
	}
	for _, c := range cases {
		if got := Master(c.nodes, noon, waits.Silence); got != c.want {
			t.Errorf("%s: %s leads, want %s", c.what, got, c.want)
		}
	}
}

func TestWhoLosesTheClusterGivesItsHomesUp(t *testing.T) {
	cases := []struct {
		what string
		self string
		all  []Node
		want bool
	}{
		{"alone from the start", "mac", []Node{heard("mac", 1, 0)}, false},
		{"another one answers", "builder", []Node{heard("builder", 1, 0), heard("mac", 9, 20*time.Hour), heard("rocky", 0, time.Minute)}, false},
		{"nobody answers, for a short time", "builder", []Node{heard("builder", 1, 0), heard("mac", 9, 3*time.Hour)}, false},
		{"nobody answers, for too long", "builder", []Node{heard("builder", 1, 0), heard("mac", 9, 5*time.Hour)}, true},
		{"nobody outranks the one that is left", "mac", []Node{heard("mac", 9, 0), heard("builder", 1, 50*time.Hour)}, false},
	}
	for _, c := range cases {
		if got := Lost(c.self, c.all, noon, waits.Grace); got != c.want {
			t.Errorf("%s: lost %t, want %t", c.what, got, c.want)
		}
	}
}

func one(t *testing.T, homes []Home, name string) Home {
	t.Helper()
	h, ok := HomeNamed(homes, name)
	if !ok {
		t.Fatalf("no %s in %+v", name, homes)
	}
	return h
}

func TestTheMasterListsWhoHoldsEachHome(t *testing.T) {
	nodes := []Node{heard("mac", 9, 0, "home-1", "home-2"), heard("builder", 1, time.Minute, "home-3")}
	homes := Holders(nil, nodes, noon, noon, waits)
	if h := one(t, homes, "home-3"); h.Node != "builder" || h.Holder != "builder" {
		t.Errorf("a home belongs where it is found: %+v", h)
	}
	// The owner wants it on mac. builder has not heard of that yet, then it has and lets go.
	homes[slices.Index(homes, one(t, homes, "home-3"))] = Home{Name: "home-3", Node: "mac", Changed: 9, Holder: "builder"}
	nodes[1].Holds, nodes[1].Homes = nil, []Home{{Name: "home-3", Node: "builder", Changed: 8}}
	if h := one(t, Holders(homes, nodes, noon, noon, waits), "home-3"); h.Holder != "builder" {
		t.Errorf("builder may be about to use it: %+v", h)
	}
	nodes[1].Homes[0].Changed = 9
	if h := one(t, Holders(homes, nodes, noon, noon, waits), "home-3"); h.Holder != "mac" {
		t.Errorf("mac should have it now: %+v", h)
	}
}

func TestASilentNodeKeepsItsHomesForAWhile(t *testing.T) {
	list := []Home{{Name: "home-3", Node: "builder", Holder: "builder"}}
	cases := []struct {
		what   string
		silent time.Duration
		leads  time.Duration // for how long this master has led
		want   string
	}{
		{"short", 3 * time.Hour, 30 * time.Hour, "builder"},
		{"as long as the node itself waits", 4 * time.Hour, 30 * time.Hour, "builder"},
		{"longer", 5 * time.Hour, 30 * time.Hour, ""},
		{"longer, but the master is new", 5 * time.Hour, time.Hour, "builder"},
	}
	for _, c := range cases {
		nodes := []Node{heard("mac", 9, 0), heard("builder", 1, c.silent)}
		homes := Holders(list, nodes, noon.Add(-c.leads), noon, waits)
		if h := one(t, homes, "home-3"); h.Holder != c.want {
			t.Errorf("%s: held by %q, want %q", c.what, h.Holder, c.want)
		}
	}
	forced := []Home{{Name: "home-3", Node: "mac", Holder: "builder", Forced: true}}
	nodes := []Node{heard("mac", 9, 0), heard("builder", 1, time.Hour)}
	if h := one(t, Holders(forced, nodes, noon, noon, waits), "home-3"); h.Holder != "mac" || h.Forced {
		t.Errorf("the owner forced it back: %+v", h)
	}
}

// builder is silent here, but another node has met it since.
func TestANodeThatAnotherHasMetKeepsItsHomes(t *testing.T) {
	list := []Home{{Name: "home-3", Node: "mac", Changed: 2, Holder: "builder"}}
	rocky := heard("rocky", 0, 0)
	rocky.Met = map[string]time.Time{"builder": noon.Add(-time.Hour)}
	nodes := []Node{heard("mac", 9, 0), heard("builder", 1, 9*time.Hour), rocky}
	if h := one(t, Holders(list, nodes, noon.Add(-30*time.Hour), noon, waits), "home-3"); h.Holder != "builder" {
		t.Errorf("given away too early: %+v", h)
	}
}

// The clock of the node that decides may be behind the one that decided before.
func TestTheNewestDecisionCountsWhateverTheClocksSay(t *testing.T) {
	list := []Home{{Name: "home-3", Node: "mac", Changed: noon.UnixMilli(), Holder: "mac", Given: noon.UnixMilli()}}
	early := noon.Add(-time.Minute)
	moved, known := Move(list, "home-3", "builder", Moving{Now: true}, early)
	if !known || list[0].Node != "mac" {
		t.Fatalf("known %v, the old list is now %+v", known, list)
	}
	if h := one(t, Merge(list, moved), "home-3"); h.Node != "builder" || !h.Now {
		t.Errorf("the owner's move was lost: %+v", h)
	}
	nodes := []Node{{Name: "mac", Rank: 9, Heard: early, Homes: moved}, {Name: "builder", Rank: 1, Heard: early}}
	given := Holders(moved, nodes, early.Add(-time.Hour), early, waits)
	if h := one(t, Merge(list, given), "home-3"); h.Holder != "builder" {
		t.Errorf("the master's decision was lost: %+v", h)
	}
	if _, known := Move(list, "home-9", "builder", Moving{}, early); known {
		t.Error("moved a home that does not exist")
	}
}

// Two nodes out of touch can date two decisions the same. Both must then settle on the same one.
func TestTwoDecisionsOfTheSameDateAreSettled(t *testing.T) {
	a := []Home{{Name: "home-3", Node: "rocky", Changed: 5, Holder: "mac", Given: 7}}
	b := []Home{{Name: "home-3", Node: "builder", Changed: 5, Now: true, Holder: "rocky", Given: 7}}
	ab, ba := one(t, Merge(a, b), "home-3"), one(t, Merge(b, a), "home-3")
	if ab != ba || ab.Node != "rocky" || ab.Holder != "rocky" {
		t.Errorf("one node says %+v, the other %+v", ab, ba)
	}
}

// builder's clock is ten minutes behind this one.
func TestAReportIsReadWithTheSendersClock(t *testing.T) {
	said := Node{Name: "builder", Met: map[string]time.Time{"rocky": noon.Add(-11 * time.Minute)}}
	got := said.Arrived(noon, noon.Add(-10*time.Minute))
	if !got.Heard.Equal(noon) || !got.Met["rocky"].Equal(noon.Add(-time.Minute)) {
		t.Errorf("%+v", got)
	}
}

func TestAHomeMovesOnlyWhenItsNodeHasLetGo(t *testing.T) {
	list := []Home{{Name: "home-2", Node: "builder", Holder: "mac"}}
	if o := OrdersFor("mac", list, []string{"home-2"}, false); !slices.Equal(o.GiveUp, []string{"home-2"}) || len(o.Take) != 0 {
		t.Errorf("mac: %+v", o)
	}
	if o := OrdersFor("builder", list, nil, false); len(o.Take)+len(o.GiveUp) != 0 {
		t.Errorf("builder took a home that is still in use: %+v", o)
	}
	list[0].Holder = "builder"
	if o := OrdersFor("builder", list, nil, false); !slices.Equal(o.Take, []string{"home-2"}) {
		t.Errorf("builder: %+v", o)
	}
	if o := OrdersFor("builder", list, []string{"home-2"}, true); !slices.Equal(o.GiveUp, []string{"home-2"}) || len(o.Take) != 0 {
		t.Errorf("a lost node: %+v", o)
	}
}

func TestTheNewestDecisionAboutAHomeCounts(t *testing.T) {
	mine := []Home{{Name: "home-2", Node: "mac", Changed: 1, Holder: "mac", Given: 9}, {Name: "home-1", Node: "mac", Changed: 7, Holder: "mac", Given: 1}}
	theirs := []Home{{Name: "home-2", Node: "builder", Changed: 3, Holder: "builder", Given: 5}, {Name: "home-1", Node: "rocky", Changed: 2, Holder: "builder", Given: 4}, {Name: "home-4", Node: "rocky", Changed: 1}}
	got := Merge(mine, theirs)
	if h := one(t, got, "home-2"); h.Node != "builder" || h.Holder != "mac" {
		t.Errorf("home-2: %+v", h)
	}
	if h := one(t, got, "home-1"); h.Node != "mac" || h.Holder != "builder" {
		t.Errorf("home-1: %+v", h)
	}
	if one(t, got, "home-4").Node != "rocky" {
		t.Errorf("a home nobody here knew: %+v", got)
	}
}
