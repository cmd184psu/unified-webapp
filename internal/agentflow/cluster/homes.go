package cluster

import (
	"cmp"
	"slices"
	"time"
)

// HomeNamed finds a home by its name.
func HomeNamed(homes []Home, name string) (Home, bool) {
	for _, h := range homes {
		if h.Name == name {
			return h, true
		}
	}
	return Home{}, false
}

// Holders is the master's work: it brings the list of homes up to date with what the nodes last said. A home
// nobody knew belongs to the node it is found on. leads is since when this node has been the master.
func Holders(homes []Home, nodes []Node, leads, now time.Time, w Waits) []Home {
	out := []Home{}
	for _, h := range homes {
		out = append(out, holderOf(h, nodes, leads, now, w))
	}
	for _, n := range nodes {
		for _, name := range n.Holds {
			if _, known := HomeNamed(out, name); !known {
				out = append(out, Home{Name: name, Node: n.Name, Changed: now.UnixMilli(), Holder: n.Name, Given: now.UnixMilli()})
			}
		}
	}
	slices.SortFunc(out, byName)
	return out
}

func byName(a, b Home) int { return cmp.Compare(a.Name, b.Name) }

// after dates a decision, always later than the one it replaces: that may have been made on a node whose clock
// is ahead of this one's.
func after(last int64, now time.Time) int64 { return max(last+1, now.UnixMilli()) }

// Moving is how the owner wants a home moved.
type Moving struct {
	Now    bool  // stop its running jobs, which are then done again
	Forced bool  // do not wait for a node that does not answer (M7)
	Pin    *bool // whether it stays there until the owner says otherwise; nil keeps what was said before
}

// Move is the owner's decision that a home belongs on another node. It says whether the home is known.
func Move(homes []Home, name, node string, how Moving, now time.Time) ([]Home, bool) {
	out := slices.Clone(homes)
	for i := range out {
		if out[i].Name == name {
			out[i].Node, out[i].Now, out[i].Forced = node, how.Now, how.Forced
			if how.Pin != nil {
				out[i].Pinned = *how.Pin
			}
			out[i].Changed = after(out[i].Changed, now)
			return out, true
		}
	}
	return out, false
}

// holderOf says who may work in a home now. The one that does keeps it until it has let go; only then does the
// node it belongs to get it.
func holderOf(h Home, nodes []Node, leads, now time.Time, w Waits) Home {
	for _, n := range nodes {
		if slices.Contains(n.Holds, h.Name) && !silent(n, now, w.Silence) {
			return h.givenTo(n.Name, now)
		}
	}
	if holder, known := NodeNamed(nodes, h.Holder); known && !hasLetGo(holder, h, nodes, leads, now, w) {
		return h
	}
	next, known := NodeNamed(nodes, h.Node)
	if known && !next.Closed && !silent(next, now, w.Silence) && (h.Forced || closedBy(h, nodes, now, w) || nobodyMissing(nodes, leads, now, w)) {
		h.Forced = false
		return h.givenTo(next.Name, now)
	}
	if closedBy(h, nodes, now, w) {
		return h // the next node is not there yet; the one that closed the home still vouches for it
	}
	return h.givenTo("", now)
}

func (h Home) givenTo(node string, now time.Time) Home {
	if h.Holder != node {
		h.Holder, h.Given = node, after(h.Given, now)
	}
	return h
}

// hasLetGo says whether a node that was given a home, and does not work in it, never will: it knows that the
// home belongs elsewhere now, or it has been silent for so long that it must have stopped.
func hasLetGo(n Node, h Home, nodes []Node, leads, now time.Time, w Waits) bool {
	if n.Closed {
		return true
	}
	if silent(n, now, w.Silence) {
		return h.Forced || released(n, nodes, leads, now, w.Release)
	}
	known, ok := HomeNamed(n.Homes, h.Name)
	return h.Node != n.Name && ok && known.Changed >= h.Changed
}

// closedBy says that the node which had a home answers. It has let go then, and no other node was given the home.
func closedBy(h Home, nodes []Node, now time.Time, w Waits) bool {
	holder, known := NodeNamed(nodes, h.Holder)
	return known && !silent(holder, now, w.Silence)
}

// nobodyMissing says whether no silent node could still have been given a home by an earlier master.
func nobodyMissing(nodes []Node, leads, now time.Time, w Waits) bool {
	for _, n := range nodes {
		if !n.Closed && silent(n, now, w.Silence) && !released(n, nodes, leads, now, w.Release) {
			return false
		}
	}
	return true
}

func silent(n Node, now time.Time, silence time.Duration) bool { return now.Sub(n.Heard) > silence }

// released says whether a silent node must have given its homes up by now: nobody has met it for long enough.
// A master that has just begun to lead waits as long as the one before it would have.
func released(n Node, nodes []Node, leads, now time.Time, after time.Duration) bool {
	last := n.Heard
	if leads.After(last) {
		last = leads
	}
	for _, o := range nodes {
		if met := o.Met[n.Name]; met.After(last) {
			last = met
		}
	}
	return now.Sub(last) > after
}

// LeftBy is the list after a node has closed all its homes: they still belong to it, and nobody works in them.
func LeftBy(homes []Home, node string, now time.Time) []Home {
	out := slices.Clone(homes)
	for i := range out {
		if out[i].Holder == node {
			out[i] = out[i].givenTo("", now)
		}
	}
	return out
}

// Orders is what a node has to do to match the list.
type Orders struct {
	GiveUp []string
	Take   []string
}

// OrdersFor compares the homes a node works in with the list. It gives up what belongs elsewhere, and all of
// them when it has lost the other nodes; it takes what belongs to it once the master has given it to it.
func OrdersFor(self string, homes []Home, holds []string, lost bool) Orders {
	var o Orders
	for _, name := range holds {
		h, known := HomeNamed(homes, name)
		if lost || known && h.Node != self {
			o.GiveUp = append(o.GiveUp, name)
		}
	}
	if lost {
		return o
	}
	for _, h := range homes {
		if h.Node == self && h.Holder == self && !slices.Contains(holds, h.Name) {
			o.Take = append(o.Take, h.Name)
		}
	}
	return o
}

// Merge brings another node's list into this one's. The newest decision counts, whoever made it: the owner's
// about where a home belongs, and a master's about who may work in it.
func Merge(mine, theirs []Home) []Home {
	out := slices.Clone(mine)
	for _, h := range theirs {
		i := slices.IndexFunc(out, h.sameName)
		if i < 0 {
			out = append(out, h)
			continue
		}
		if newer(h.Changed, h.Node, out[i].Changed, out[i].Node) {
			out[i].Node, out[i].Changed, out[i].Now, out[i].Forced, out[i].Pinned = h.Node, h.Changed, h.Now, h.Forced, h.Pinned
		}
		if newer(h.Given, h.Holder, out[i].Given, out[i].Holder) {
			out[i].Holder, out[i].Given = h.Holder, h.Given
		}
	}
	slices.SortFunc(out, byName)
	return out
}

// newer says whether one decision replaces another. Of two with the same date the one that names the later
// node in the alphabet counts, so that every node settles on the same.
func newer(date int64, node string, thanDate int64, thanNode string) bool {
	return date > thanDate || date == thanDate && node > thanNode
}

func (h Home) sameName(o Home) bool { return h.Name == o.Name }
