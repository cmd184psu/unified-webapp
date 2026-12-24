package cluster

import (
	"slices"
	"time"
)

// Self is what a node keeps between its rounds.
type Self struct {
	Name   string
	Homes  []Home    // the list of homes; kept when the node is switched off
	Master string    // the node that leads
	Leads  time.Time // since when this node itself leads; the zero time when it does not
	Lost   bool      // it has heard nobody for too long
}

// Round is what a node does every time it has asked the others: it learns their decisions, finds out who
// leads, brings the list up to date if that is itself, and returns what it has to do. nodes holds every node
// as last heard, this one included.
func (s Self) Round(nodes []Node, now time.Time, w Waits) (Self, Orders) {
	for _, n := range nodes {
		if n.Name != s.Name && !silent(n, now, w.Silence) {
			s.Homes = Merge(s.Homes, n.Homes)
		}
	}
	s.Lost = Lost(s.Name, nodes, now, w.Grace)
	s.Master = Master(nodes, now, w.Silence)
	if s.Master != s.Name {
		s.Leads = time.Time{}
	} else if s.Leads.IsZero() {
		s.Leads = now
	}
	if s.Master == s.Name && !s.Lost {
		s.Homes = Holders(s.Homes, withList(nodes, s), s.Leads, now, w)
	}
	me, _ := NodeNamed(nodes, s.Name)
	orders := OrdersFor(s.Name, s.Homes, me.Holds, s.Lost)
	orders.Take = notInUse(orders.Take, nodes, now, w)
	return s, orders
}

// notInUse leaves out the homes that another node says it still works in, whatever the list says.
func notInUse(homes []string, nodes []Node, now time.Time, w Waits) []string {
	var out []string
	for _, h := range homes {
		if !usedByAny(h, nodes, now, w) {
			out = append(out, h)
		}
	}
	return out
}

func usedByAny(home string, nodes []Node, now time.Time, w Waits) bool {
	for _, n := range nodes {
		if slices.Contains(n.Holds, home) && !silent(n, now, w.Silence) {
			return true
		}
	}
	return false
}

// withList gives this node's entry the list it has just learned.
func withList(nodes []Node, s Self) []Node {
	out := make([]Node, len(nodes))
	copy(out, nodes)
	for i := range out {
		if out[i].Name == s.Name {
			out[i].Homes = s.Homes
		}
	}
	return out
}
