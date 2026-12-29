package api

import (
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/cluster"
	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// provider adds a provider with one model and a key to a node.
func (n *clusterNode) provider(name, host, key string) {
	n.t.Helper()
	b := store.Backend{Name: name, Host: host, APIType: "openai_compatible", Slots: 2, Models: []store.BackendModel{{Model: "m-" + name}}}
	moveMust(n.t, n.eng.AddBackend(n.t.Context(), "t", b))
	moveMust(n.t, n.st.SetBackendKey(n.t.Context(), "t", name, key))
}

// setting is what a node has for a setting.
func (n *clusterNode) setting(key string) string {
	n.t.Helper()
	all, err := n.st.RawSettings(n.t.Context())
	moveMust(n.t, err)
	return all[key]
}

// providerState is "none", or whether the provider is on, and its key.
func (n *clusterNode) providerState(name string) string {
	n.t.Helper()
	b, err := n.st.GetBackend(n.t.Context(), name)
	if err != nil {
		return "none"
	}
	key, err := n.st.BackendKey(n.t.Context(), name)
	moveMust(n.t, err)
	if b.Retired {
		return "off " + key
	}
	return "on " + key
}

func wantText(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("%s is %q, want %q", what, got, want)
	}
}

func TestWhatIsSetOnOneNodeCountsOnAll(t *testing.T) {
	a, b := newClusterNode(t, "a", "2"), newClusterNode(t, "b", "1")
	a.provider("cloud", "https://cloud.example.net", "key-1")
	a.provider("own", "http://127.0.0.1:11434", "")
	a.set("max_attempts", "7", "verify_slots", "9")
	pairNodes(t, a, b)
	moveMust(t, b.api.joins(t.Context()))
	step(a, b)
	wantText(t, "tries on b", b.setting("max_attempts"), "7")
	wantText(t, "checks at once on b", b.setting("verify_slots"), "9")
	wantText(t, "the name of b", b.setting("node_name"), "b")
	wantText(t, "cloud on b", b.providerState("cloud"), "on key-1")
	wantText(t, "a's own provider on b", b.providerState("own"), "none")

	_, err := b.eng.RetireBackend(t.Context(), "t", "cloud", engine.RetireOptions{})
	moveMust(t, err)
	b.set("max_attempts", "8")
	step(b, a)
	wantText(t, "cloud on a", a.providerState("cloud"), "off key-1")
	wantText(t, "tries on a", a.setting("max_attempts"), "8")

	moveMust(t, a.eng.DeleteBackend(t.Context(), "t", "cloud"))
	step(a, b)
	wantText(t, "cloud on b after its removal on a", b.providerState("cloud"), "none")
	wantText(t, "a's own provider", a.providerState("own"), "on ")
}

func TestANodeThatJoinsBringsItsProviders(t *testing.T) {
	a, b := newClusterNode(t, "a", "2"), newClusterNode(t, "b", "1")
	a.provider("first", "https://first.example.net", "key-1")
	b.provider("second", "https://second.example.net", "key-2")
	b.set("max_attempts", "9")
	pairNodes(t, a, b)
	moveMust(t, b.api.joins(t.Context()))
	step(b, a, b, a)
	for _, n := range []*clusterNode{a, b} {
		wantText(t, "first on "+n.name, n.providerState("first"), "on key-1")
		wantText(t, "second on "+n.name, n.providerState("second"), "on key-2")
		wantText(t, "tries on "+n.name, n.setting("max_attempts"), "5")
	}
}

func TestSharedSettingsComeToRest(t *testing.T) {
	a, b := newClusterNode(t, "a", "2"), newClusterNode(t, "b", "1")
	a.provider("cloud", "https://cloud.example.net", "key-1")
	pairNodes(t, a, b)
	moveMust(t, b.api.joins(t.Context()))
	step(a, b, a, b)
	before, err := a.st.SharedMark(t.Context())
	moveMust(t, err)
	time.Sleep(5 * time.Millisecond)
	step(a, b, a, b)
	for _, n := range []*clusterNode{a, b} {
		after, err := n.st.SharedMark(t.Context())
		moveMust(t, err)
		if after.Changed != before.Changed || after.By != before.By {
			t.Fatalf("%s: nothing was changed, but the date went from %+v to %+v", n.name, before, after)
		}
	}
}

// untilHomeUsedUp steps the nodes until a node has exactly want used-up records, and returns them.
func (n *clusterNode) untilHomeUsedUp(want int, nodes ...*clusterNode) []store.HomeUsedUp {
	n.t.Helper()
	var list []store.HomeUsedUp
	for end := time.Now().Add(6 * time.Second); time.Now().Before(end); time.Sleep(30 * time.Millisecond) {
		step(nodes...)
		var err error
		if list, err = n.st.ListHomeUsedUp(n.t.Context()); err != nil {
			moveMust(n.t, err)
		}
		if len(list) == want {
			return list
		}
	}
	n.t.Fatalf("%s has used-up records %+v, want %d", n.name, list, want)
	return list
}

// wantHomeUsedUp checks that list is exactly one record for home and model, back at until.
func wantHomeUsedUp(t *testing.T, list []store.HomeUsedUp, home, model string, until int64) {
	t.Helper()
	if len(list) != 1 || list[0].Home != home || list[0].Model != model || list[0].Until != until {
		t.Fatalf("used-up records are %+v, want only %s %s until %d", list, home, model, until)
	}
}

func TestLimitHomeUsedUpSurvivesNodeMove(t *testing.T) {
	freebuffStandIn(t)
	ctx := t.Context()
	mac, box := newClusterNode(t, "mac", "9", "home-1", "home-2"), newClusterNode(t, "box", "1")
	pairNodes(t, mac, box)
	mac.until("home-1 home-2", mac, box)
	now := time.Now()
	until := now.Add(2 * time.Hour).UnixMilli()
	moveMust(t, mac.st.NoteHomeUsedUp(ctx, "home-2", "DeepSeek", until, store.RefusalHours, now))
	moveMust(t, box.api.moveHome(ctx, "home-2", "box", cluster.Moving{}))
	box.until("home-2", box, mac)
	wantHomeUsedUp(t, box.untilHomeUsedUp(1, mac, box), "home-2", "DeepSeek", until)
	_, err := box.st.ClearHomeUsedUp(ctx, "home-2", "DeepSeek")
	moveMust(t, err)
	mac.untilHomeUsedUp(0, mac, box)
}

func TestChangedSettings(t *testing.T) {
	got := changedSettings(map[string]string{"a": "1", "b": "2"}, map[string]string{"a": "1", "b": "3", "c": "4"})
	if len(got) != 2 || got["b"] != "3" || got["c"] != "4" {
		t.Errorf("got %v, want b and c", got)
	}
}
