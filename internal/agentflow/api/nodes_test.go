package api

import (
	"net/http"
	"testing"
)

func (n *clusterNode) nodes() NodesView {
	n.t.Helper()
	return decode[NodesView](n.t, n.ok("GET", "/api/nodes", nil, http.StatusOK))
}

// node finds a node on another's page.
func (n *clusterNode) node(name string) NodeView {
	n.t.Helper()
	for _, v := range n.nodes().Nodes {
		if v.Name == name {
			return v
		}
	}
	n.t.Fatalf("%s does not show %s: %+v", n.name, name, n.nodes().Nodes)
	return NodeView{}
}

func TestTheNodesPageShowsAndMovesHomesFromAnyNode(t *testing.T) {
	freebuffStandIn(t)
	mac, box := newClusterNode(t, "mac", "9", "home-1", "home-2"), newClusterNode(t, "box", "1")
	pairNodes(t, mac, box)
	step(mac, box, mac, box)
	for _, n := range []*clusterNode{mac, box} {
		view := n.nodes()
		if len(view.Nodes) != 2 || len(view.Homes) != 2 {
			t.Fatalf("%s shows %+v", n.name, view)
		}
		if m := n.node("mac"); !m.Leads || m.Silent || m.Here != (n == mac) || len(m.Homes) != 2 {
			t.Errorf("%s shows mac as %+v", n.name, m)
		}
	}
	view := decode[NodesView](t, box.ok("PUT", "/api/nodes/homes/home-2", map[string]any{"node": "box"}, http.StatusOK))
	if h := view.Homes[1]; h.Name != "home-2" || h.Node != "box" || !h.Moving {
		t.Errorf("right after the move: %+v", h)
	}
	box.until("home-2", box, mac)
	step(mac, box)
	if h := mac.nodes().Homes[1]; h.Node != "box" || h.Moving {
		t.Errorf("after the move: %+v", h)
	}
	mac.ok("PUT", "/api/nodes/homes/home-9", map[string]any{"node": "box"}, http.StatusNotFound)
	mac.ok("PUT", "/api/nodes/homes/home-1", map[string]any{"node": "nowhere"}, http.StatusBadRequest)
}

func TestANodeIsDrainedAndRankedFromAnother(t *testing.T) {
	freebuffStandIn(t)
	mac, box := newClusterNode(t, "mac", "5"), newClusterNode(t, "box", "1")
	pairNodes(t, mac, box)
	step(mac, box, mac, box)
	mac.ok("PUT", "/api/nodes/box", map[string]any{"draining": true}, http.StatusOK)
	hold, err := box.st.ServiceHold(t.Context())
	moveMust(t, err)
	if hold.Reason == "" {
		t.Error("box still takes work")
	}
	step(mac, box)
	if !mac.node("box").Draining || mac.node("mac").Draining {
		t.Errorf("mac shows %+v", mac.nodes().Nodes)
	}
	mac.ok("PUT", "/api/nodes/box", map[string]any{"draining": false, "rank": 7}, http.StatusOK)
	step(mac, box)
	if v := mac.node("box"); v.Draining || v.Rank != 7 || !v.Leads {
		t.Errorf("mac shows box as %+v", v)
	}
	mac.ok("PUT", "/api/nodes/mac", map[string]any{"rank": 8}, http.StatusOK)
	step(mac, box)
	if !box.node("mac").Leads {
		t.Errorf("box shows %+v", box.nodes().Nodes)
	}
	mac.ok("PUT", "/api/nodes/nowhere", map[string]any{"rank": 8}, http.StatusNotFound)
}

func TestANodeIsRemovedOnlyWhenNothingIsLeftOnIt(t *testing.T) {
	freebuffStandIn(t)
	mac, box := newClusterNode(t, "mac", "9", "home-1"), newClusterNode(t, "box", "1", "home-2")
	pairNodes(t, mac, box)
	step(mac, box, mac, box)
	mac.ok("DELETE", "/api/nodes/box", nil, http.StatusConflict)
	mac.ok("PUT", "/api/nodes/homes/home-2", map[string]any{"node": "mac"}, http.StatusOK)
	mac.until("home-1 home-2", mac, box)
	step(mac, box)
	if view := decode[NodesView](t, mac.ok("DELETE", "/api/nodes/box", nil, http.StatusOK)); len(view.Nodes) != 1 || len(view.Homes) != 2 {
		t.Errorf("after the removal: %+v", view)
	}
	if left := box.nodes().Nodes; len(left) != 1 {
		t.Errorf("box still knows %+v", left)
	}
	mac.ok("DELETE", "/api/nodes/mac", nil, http.StatusBadRequest)
}
