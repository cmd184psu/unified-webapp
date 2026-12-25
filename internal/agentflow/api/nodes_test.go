package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/peerclient"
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

// pairByCode lets b join a with a code, as the owner does on their pages.
func pairByCode(t *testing.T, a, b *clusterNode) {
	t.Helper()
	peerclient.ResetBreakersForTest()
	b.ok("POST", "/api/peers/accept", map[string]string{"a_url": a.web.URL, "code": a.invites(b.name), "name": a.name, "b_url": b.web.URL}, http.StatusOK)
}

// invites gets a code for another node.
func (n *clusterNode) invites(name string) string {
	n.t.Helper()
	return decode[map[string]string](n.t, n.ok("POST", "/api/peers/invite", map[string]string{"name": name}, http.StatusOK))["code"]
}

// names are the nodes a node knows, itself included.
func (n *clusterNode) names() string {
	n.t.Helper()
	var out []string
	for _, node := range n.nodes().Nodes {
		out = append(out, node.Name)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func untilKnown(t *testing.T, want string, nodes ...*clusterNode) {
	t.Helper()
	got := map[string]string{}
	for end := time.Now().Add(6 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		step(nodes...)
		alike := true
		for _, n := range nodes {
			got[n.name] = n.names()
			alike = alike && got[n.name] == want
		}
		if alike {
			return
		}
	}
	t.Fatalf("the nodes know %v, want %q everywhere", got, want)
}

func TestNodesIntroduceEachOtherAndARemovalCountsEverywhere(t *testing.T) {
	a, b, c := newClusterNode(t, "a", "3", "home-1"), newClusterNode(t, "b", "2"), newClusterNode(t, "c", "1")
	pairByCode(t, a, b)
	pairByCode(t, a, c)
	untilKnown(t, "a b c", a, b, c)

	a.ok("DELETE", "/api/nodes/c", nil, http.StatusOK)
	untilKnown(t, "a b", a, b)
	step(a, b, c, a, b, c)
	wantText(t, "what c knows", c.names(), "c")
	wantText(t, "what a knows", a.names(), "a b")

	pairByCode(t, a, c)
	untilKnown(t, "a b c", a, b, c)
}

func TestANodeWithOthersJoinsNobody(t *testing.T) {
	a, b, c := newClusterNode(t, "a", "3"), newClusterNode(t, "b", "2"), newClusterNode(t, "c", "1")
	pairByCode(t, a, b)
	a.ok("POST", "/api/peers/accept", map[string]string{"a_url": c.web.URL, "code": c.invites("a"), "name": "c", "b_url": a.web.URL}, http.StatusConflict)
	wantText(t, "what a knows", a.names(), "a b")
}

// needs are what a node announces to the owner about its nodes.
func (n *clusterNode) needs() []string {
	n.t.Helper()
	needs, err := n.api.nodeNeeds(n.t.Context())
	moveMust(n.t, err)
	out := []string{}
	for _, need := range needs {
		out = append(out, need.Message)
	}
	return out
}

// A node that is starting again answers 503 for some seconds. That is no trouble of the node that asked it.
func TestANodeThatIsStartingIsNotAnnounced(t *testing.T) {
	a, b := newClusterNode(t, "a", "3", "home-1"), newClusterNode(t, "b", "2")
	pairNodes(t, a, b)
	for status, want := range map[int]int{http.StatusServiceUnavailable: 0, http.StatusForbidden: 1} {
		err := &peerclient.HTTPError{StatusCode: status}
		a.api.cluster.ownIssue = nodeIssue{text: err.Error(), away: notThere(err)}
		if got := a.needs(); len(got) != want {
			t.Errorf("after an answer %d: %q, want %d", status, got, want)
		}
	}
}

// home finds a home on a node's Seats page.
func (n *clusterNode) home(name string) Home {
	n.t.Helper()
	for _, h := range decode[HomesView](n.t, n.ok("GET", "/api/homes", nil, http.StatusOK)).Homes {
		if h.Name == name {
			return h
		}
	}
	return Home{}
}

func TestTheSeatsPageShowsWhatSeatsDoOnOtherNodes(t *testing.T) {
	freebuffStandIn(t)
	mac, box := newClusterNode(t, "mac", "9", "home-1"), newClusterNode(t, "box", "1", "home-2")
	pairNodes(t, mac, box)
	box.until("home-2", mac, box)
	seats, err := box.api.homeSeats(t.Context())
	moveMust(t, err)
	stage := box.busy(seats[0].Backend)
	h := mac.home("home-2")
	if h.State != HomeAway || h.There != HomeSignedOut || h.Node != "box" || len(h.Seats) != 2 {
		t.Fatalf("mac shows %+v", h)
	}
	if s := h.Seats[0]; s.Peer != "box" || !s.Open || s.Job == nil || s.Job.Stage != stage {
		t.Errorf("the busy seat: %+v", s)
	}
	if own := mac.home("home-1"); own.State == HomeAway || own.Seats[0].Peer != "" {
		t.Errorf("a home of its own: %+v", own)
	}
	if info := mac.ok("GET", "/api/peers/box/seats/home-2-a/terminal/info", nil, http.StatusOK); !strings.Contains(string(info), `"terminal":true`) {
		t.Errorf("the terminal on box: %s", info)
	}
	box.cutOff.Store(true)
	if h := mac.home("home-2"); h.Name != "" {
		t.Errorf("a node that does not answer: %+v", h)
	}
}

func TestANodeThatStaysAwayIsAnnounced(t *testing.T) {
	freebuffStandIn(t)
	mac, box := newClusterNode(t, "mac", "9", "home-1"), newClusterNode(t, "box", "1")
	pairNodes(t, mac, box)
	step(mac, box, mac, box)
	if needs := mac.needs(); len(needs) != 0 {
		t.Fatalf("with all nodes there: %v", needs)
	}
	box.cutOff.Store(true)
	time.Sleep(350 * time.Millisecond) // longer than node_silence
	step(mac)
	if needs := mac.needs(); len(needs) != 0 {
		t.Errorf("a silent node that has nothing is announced: %v", needs)
	}
	box.cutOff.Store(false)
	mac.ok("PUT", "/api/nodes/homes/home-1", map[string]any{"node": "box"}, http.StatusOK)
	box.until("home-1", mac, box)
	box.cutOff.Store(true)
	time.Sleep(350 * time.Millisecond)
	step(mac)
	if needs := mac.needs(); len(needs) != 1 || !strings.Contains(needs[0], "box has not answered since") || !strings.Contains(needs[0], "Home 1") {
		t.Errorf("announced: %v", needs)
	}
}

// A node that starts again is away for seconds. That is no matter for the owner, but a node that refuses is.
func TestAShortAbsenceIsNotAnnounced(t *testing.T) {
	freebuffStandIn(t)
	mac, box := newClusterNode(t, "mac", "9", "home-1"), newClusterNode(t, "box", "1", "home-2")
	pairNodes(t, mac, box)
	step(mac, box, mac, box)
	mac.set("home_release", "90s", "home_grace", "80s", "node_silence", "60s")
	mac.api.clusterIssue("box", &peerclient.HTTPError{StatusCode: http.StatusServiceUnavailable, Code: "peer_unavailable"})
	if needs := mac.needs(); len(needs) != 0 {
		t.Errorf("announced at once: %v", needs)
	}
	if got := mac.api.issueOf("box").text; !strings.Contains(got, "503") {
		t.Errorf("the Nodes page says %q", got)
	}
	mac.api.clusterIssue("box", &peerclient.HTTPError{StatusCode: http.StatusUnauthorized, Code: "unauthorized"})
	if needs := mac.needs(); len(needs) != 1 || !strings.Contains(needs[0], "401") {
		t.Errorf("a refusal: %v", needs)
	}
}

func TestANodeKeepsItsNameWhileItHasOthers(t *testing.T) {
	mac, box := newClusterNode(t, "mac", "9"), newClusterNode(t, "box", "1")
	mac.ok("PUT", "/api/settings", map[string]string{"node_name": "studio"}, http.StatusOK)
	mac.ok("PUT", "/api/settings", map[string]string{"node_name": "mac"}, http.StatusOK)
	pairNodes(t, mac, box)
	mac.ok("PUT", "/api/settings", map[string]string{"node_name": "studio"}, http.StatusBadRequest)
	mac.ok("PUT", "/api/settings", map[string]string{"node_name": "mac"}, http.StatusOK)
}
