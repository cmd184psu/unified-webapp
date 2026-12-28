// Package cluster decides, from what the nodes last said about themselves, which node leads and which node
// works in each home. It only decides: asking the nodes and acting on the answers is done elsewhere.
package cluster

import (
	"time"
)

// Node is what one node last said about itself.
type Node struct {
	Name     string
	Rank     int                  // the owner's order: the highest that answers leads
	Heard    time.Time            // when it last reported, at first when it was paired; for the node itself, now
	Holds    []string             // the homes it works in
	Homes    []Home               // the list of homes as it knows it
	Seats    map[string][]string  // the seats of each home it knows
	Met      map[string]time.Time // when each other node last reported to it
	Draining bool                 // it takes no new work
	Checks   int                  // how many checks it runs at once for other nodes
	Free     []string             // the seats that could write a task for another node now
	Idle     []string             // the homes it has open and ready, with no work in them; none while it lacks a seat itself
	On       map[string]bool      // whether each home it works in is switched on
	Closed   bool                 // its computer is shutting down, and it has closed its homes; Idle are then those it leaves behind
}

// Home is one Freebuff account with its seats, and the node it belongs on. Only one node works in it at a
// time (H1, M4).
type Home struct {
	Name    string `json:"name"`
	Node    string `json:"node"`             // where the owner wants it
	Changed int64  `json:"changed"`          // when that was decided, Unix ms; the newest decision counts
	Now     bool   `json:"now,omitempty"`    // running jobs are stopped, not waited for
	Forced  bool   `json:"forced,omitempty"` // taken from a node that does not answer, without the wait (M7)
	Holder  string `json:"holder"`           // the node that may work in it, by the master's word; empty for none
	Given   int64  `json:"given,omitempty"`  // when a master decided that, Unix ms; the newest decision counts
	Pinned  bool   `json:"pinned,omitempty"` // the owner chose the node: no other one takes it, also when it is idle
}

// Waits are the times the owner can set.
type Waits struct {
	Silence time.Duration // a node that has not answered for this long does not lead
	Grace   time.Duration // a node that has lost all others keeps its homes for this long (M6)
	Release time.Duration // the master takes a silent node's homes to be free after this long, a little more than Grace
}

// Arrived is a report as this node keeps it: heard now, and with the sender's times put into this node's.
func (n Node) Arrived(here, there time.Time) Node {
	n.Heard = here
	met := map[string]time.Time{}
	for name, at := range n.Met {
		met[name] = at.Add(here.Sub(there))
	}
	n.Met = met
	return n
}

// NodeNamed finds a node by its name.
func NodeNamed(nodes []Node, name string) (Node, bool) {
	for _, n := range nodes {
		if n.Name == name {
			return n, true
		}
	}
	return Node{}, false
}

// Master is the node that leads: the highest rank that answers. Every node comes to the same answer from the
// same facts, and a returning node of a higher rank takes over (M5, the bully method).
func Master(nodes []Node, now time.Time, silence time.Duration) string {
	var best Node
	for _, n := range nodes {
		if now.Sub(n.Heard) > silence {
			continue
		}
		if best.Name == "" || before(n, best) {
			best = n
		}
	}
	return best.Name
}

func before(a, b Node) bool {
	if a.Rank != b.Rank {
		return a.Rank > b.Rank
	}
	return a.Name < b.Name
}

// Lost says whether a node has heard no other one for so long that it must give its homes up. The node with
// the highest rank of all never has: it leads, whoever is away.
func Lost(self string, nodes []Node, now time.Time, grace time.Duration) bool {
	me, known := NodeNamed(nodes, self)
	if !known {
		return false
	}
	outranked := false
	for _, n := range nodes {
		if n.Name == self {
			continue
		}
		if now.Sub(n.Heard) <= grace {
			return false
		}
		outranked = outranked || before(n, me)
	}
	return outranked
}
