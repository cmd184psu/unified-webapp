package cluster

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"
	"time"
)

// simNode is a node of the simulation, with what it keeps when it is switched off.
type simNode struct {
	Node
	peers  map[string]Node // what the others last told it
	self   Self
	ahead  time.Duration // how wrong its clock is
	on     bool
	cutOff bool // it runs, but reaches nobody
}

type simulation struct {
	nodes    []*simNode
	now      time.Time
	rnd      *rand.Rand
	moves    int
	claims   int
	closed   int
	quiet    bool // nobody needs a seat any more
	takes    int
	clash    map[string]time.Time // when a home was last used twice by nodes out of touch
	accepted int
}

func newSimulation(seed int64) *simulation {
	s := &simulation{now: noon, rnd: rand.New(rand.NewSource(seed)), clash: map[string]time.Time{}}
	for i, name := range []string{"mac", "builder", "rocky"} {
		n := &simNode{Node: Node{Name: name, Rank: 9 - i}, peers: map[string]Node{}, self: Self{Name: name}, on: true}
		n.ahead = time.Duration(s.rnd.Intn(181)-90) * time.Second
		n.Holds = []string{fmt.Sprintf("home-%d", i+1)}
		s.nodes = append(s.nodes, n)
	}
	for _, n := range s.nodes { // they have been paired, and so have heard each other once
		for _, o := range s.nodes {
			if o != n {
				n.peers[o.Name] = s.told(n, o)
			}
		}
	}
	return s
}

func (s *simulation) reaches(a, b *simNode) bool { return a.on && b.on && !a.cutOff && !b.cutOff }

// tick is one round of one node: it asks the others, decides, and acts.
func (s *simulation) tick(n *simNode) {
	for _, o := range s.nodes {
		if o != n && s.reaches(n, o) {
			n.peers[o.Name], o.peers[n.Name] = s.told(n, o), s.told(o, n) // each tells the other
		}
	}
	all := []Node{{Name: n.Name, Rank: n.Rank, Heard: s.clock(n), Holds: n.Holds}}
	for _, o := range s.nodes {
		if p, ok := n.peers[o.Name]; ok {
			all = append(all, p)
		}
	}
	n.Idle = slices.Clone(n.Holds)
	var o Orders
	n.self, o = n.self.Round(all, s.clock(n), waits)
	if !s.quiet && !n.self.Lost && s.rnd.Intn(40) == 0 { // it has work and no free seat
		home := Claim(n.Name, n.self.Homes, all, []string{"home-1", "home-2", "home-3"}, s.clock(n), waits)
		if homes, found := Move(n.self.Homes, home, n.Name, Moving{}, s.clock(n)); found {
			n.self.Homes = homes
			s.claims++
		}
	}
	for _, h := range o.GiveUp {
		i := slices.Index(n.Holds, h)
		n.Holds = slices.Delete(n.Holds, i, i+1)
	}
	n.Holds = append(n.Holds, o.Take...)
	s.takes += len(o.Take)
}

func (s *simulation) clock(n *simNode) time.Time { return s.now.Add(n.ahead) }

// told is what one node hears from another.
func (s *simulation) told(hears, says *simNode) Node {
	said := Node{Name: says.Name, Rank: says.Rank, Closed: says.Closed, Idle: slices.Clone(says.Idle), Holds: slices.Clone(says.Holds), Homes: slices.Clone(says.self.Homes), Met: says.met()}
	return said.Arrived(s.clock(hears), s.clock(says))
}

func (n *simNode) met() map[string]time.Time {
	out := map[string]time.Time{}
	for name, p := range n.peers {
		out[name] = p.Heard
	}
	return out
}

// surprise lets something happen: a node goes off or comes back, loses the others, or the owner moves a home.
func (s *simulation) surprise() {
	n := s.nodes[s.rnd.Intn(len(s.nodes))]
	switch s.rnd.Intn(5) {
	case 4:
		s.shutDown(n)
	case 0:
		n.Closed = false
		n.on = !n.on
		n.self.Leads, n.Holds = time.Time{}, nil // a start begins with nothing; the list says what it may use
	case 1:
		// The node that leads by rank keeps its homes when it is cut off, which the design accepts (M7).
		n.cutOff = !n.cutOff && n.Name != "mac"
	default:
		if n.on && len(n.self.Homes) > 0 {
			i := s.rnd.Intn(len(n.self.Homes))
			to := s.nodes[s.rnd.Intn(len(s.nodes))].Name
			n.self.Homes, _ = Move(n.self.Homes, n.self.Homes[i].Name, to, Moving{}, s.clock(n))
			s.moves++
		}
	}
}

// shutDown switches a node off in order: it closes its homes and tells the others.
func (s *simulation) shutDown(n *simNode) {
	if !n.on {
		return
	}
	n.self.Homes = LeftBy(n.self.Homes, n.Name, s.clock(n))
	n.Holds, n.Closed = nil, true
	for _, o := range s.nodes {
		if o != n && s.reaches(n, o) {
			o.peers[n.Name] = s.told(o, n)
		}
	}
	n.on, n.self.Leads = false, time.Time{}
	s.closed++
}

// calm has every node on and in touch for a while.
func (s *simulation) calm(t *testing.T, seed int64) {
	t.Helper()
	s.quiet = true
	for _, n := range s.nodes {
		n.on, n.cutOff, n.Closed = true, false, false
	}
	for step := 0; step < 30; step++ {
		s.now = s.now.Add(20 * time.Second)
		s.tick(s.nodes[step%len(s.nodes)])
		s.check(t, seed, step)
	}
	for _, n := range s.nodes {
		for _, h := range n.self.Homes {
			if at, _ := NodeNamed(s.all(), h.Node); !slices.Contains(at.Holds, h.Name) {
				t.Fatalf("run %d: %s belongs to %s, which does not use it: %+v", seed, h.Name, h.Node, n.self.Homes)
			}
		}
	}
}

func (s *simulation) all() []Node {
	out := []Node{}
	for _, n := range s.nodes {
		out = append(out, n.Node)
	}
	return out
}

// Whatever goes wrong, no home is ever worked in on two nodes at once (H1), and when all is well again each is used
// where the owner wants it.
func TestNoHomeIsEverUsedTwice(t *testing.T) {
	moves, takes, accepted, claims, closed := 0, 0, 0, 0, 0
	for seed := int64(1); seed <= 200; seed++ {
		s := newSimulation(seed)
		for step := 0; step < 3000; step++ {
			s.now = s.now.Add(20 * time.Second)
			if s.rnd.Intn(60) == 0 {
				s.surprise()
			}
			if n := s.nodes[step%len(s.nodes)]; n.on {
				s.tick(n)
			}
			s.check(t, seed, step)
		}
		s.calm(t, seed)
		moves, takes, accepted = moves+s.moves, takes+s.takes, accepted+s.accepted
		claims, closed = claims+s.claims, closed+s.closed
	}
	if takes < 1000 {
		t.Fatalf("only %d homes changed hands in %d moves: the simulation proves little", takes, moves)
	}
	t.Logf("%d moves by the owner, %d claims, %d shutdowns, %d homes changed hands, %d rounds of the accepted case", moves, claims, closed, takes, accepted)
}

// check fails when a home is used on two nodes. One case is accepted (M7): the node that outranks all others
// goes on alone while it cannot reach the other one. It must be over soon after the two are in touch.
func (s *simulation) check(t *testing.T, seed int64, step int) {
	t.Helper()
	user := map[string]*simNode{}
	for _, n := range s.nodes {
		for _, h := range n.Holds {
			other := user[h]
			user[h] = n
			if other == nil || !n.on || !other.on {
				continue
			}
			if other.Name == "mac" && !s.reaches(n, other) {
				s.clash[h] = s.now
				s.accepted++
				continue
			}
			if s.now.Sub(s.clash[h]) > 2*time.Minute {
				t.Fatalf("run %d, step %d: %s is used on %s and %s", seed, step, h, other.Name, n.Name)
			}
		}
	}
}
