package cluster

import (
	"slices"
	"time"
)

// Claim names the home that a node without a free seat takes for its work: a whole home that another node has open
// with no work in it, that this node can use (M41), and that the owner has not given to a node for
// good. It takes one at a time. Empty when there is none.
func Claim(self string, homes []Home, nodes []Node, usable []string, now time.Time, w Waits) string {
	me, _ := NodeNamed(nodes, self)
	for _, h := range homes {
		if h.Node == self && !slices.Contains(me.Holds, h.Name) && arrivesSoon(h, self, nodes, now, w) {
			return ""
		}
	}
	for _, h := range homes {
		at, known := NodeNamed(nodes, h.Node)
		if known && !h.Pinned && at.Name != self && (at.Closed || !silent(at, now, w.Silence)) && slices.Contains(at.Idle, h.Name) && slices.Contains(usable, h.Name) {
			return h.Name
		}
	}
	return ""
}

// arrivesSoon says whether a home on its way to a node waits for nobody who is silent.
func arrivesSoon(h Home, self string, nodes []Node, now time.Time, w Waits) bool {
	holder, known := NodeNamed(nodes, h.Holder)
	return h.Holder == self || known && (holder.Closed || !silent(holder, now, w.Silence))
}
