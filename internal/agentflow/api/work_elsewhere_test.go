package api

import (
	"net/http"
	"path/filepath"
	"testing"
)

// elsewhere is what a node's Projects page shows of the other nodes.
func (n *clusterNode) elsewhere() []WorkElsewhere {
	n.t.Helper()
	return decode[WorkPage](n.t, n.ok("GET", "/api/work", nil, http.StatusOK)).Elsewhere
}

// The owner looks at one computer's page and sees a seat at work. The page must say what it works on.
func TestTheProjectsPageShowsWhatIsBuiltOnOtherNodes(t *testing.T) {
	mac, box := newClusterNode(t, "mac", "9"), newClusterNode(t, "box", "1")
	pairNodes(t, mac, box)
	step(mac, box, mac, box)
	mac.agreedBuild()
	got := box.elsewhere()
	if len(got) != 1 || got[0].Node != "mac" || got[0].URL != mac.web.URL || len(got[0].Cards) != 1 || got[0].Cards[0].Title != "first" {
		t.Fatalf("box shows %+v", got)
	}
	if own := mac.elsewhere(); len(own) != 0 {
		t.Errorf("mac shows its own work as box's: %+v", own)
	}
	mac.cutOff.Store(true)
	if got := box.elsewhere(); len(got) != 0 {
		t.Errorf("a node that does not answer: %+v", got)
	}
}

// A lent build is a card of its owner's already; no page shows it twice.
func TestALentBuildIsNotShownTwice(t *testing.T) {
	mac, box := newClusterNode(t, "mac", "9"), newClusterNode(t, "box", "1")
	box.set("copies_folder", filepath.Join(t.TempDir(), "copies"))
	pairNodes(t, mac, box)
	step(mac, box, mac, box)
	page, _ := mac.agreedBuild()
	mac.ok("PUT", page+"/node", map[string]any{"node": "box"}, http.StatusOK)
	mac.untilBuiltOn(page, "box", mac, box)
	if a, b := mac.elsewhere(), box.elsewhere(); len(a)+len(b) != 0 {
		t.Errorf("mac shows %+v, box shows %+v", a, b)
	}
}
