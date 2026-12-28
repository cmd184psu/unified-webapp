package engine

import (
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestANodeLacksASeatOnlyWhenThePoolIsWantedAndTaken(t *testing.T) {
	seat := store.Backend{Name: "s1", APIType: "freebuff_seat", Slots: 1, Models: []store.BackendModel{{Model: "m"}}}
	pool := []store.Seat{{Callsign: "s1", Backend: "s1", DesiredState: "running"}}
	settings := store.Settings{RoleSources: map[string][]string{"worker": {store.SeatPool}, "reviewer": {"other"}}}
	v := &view{snap: store.Snapshot{Settings: settings, Backends: []store.Backend{seat}, Seats: pool}, free: map[string]int{"s1": 1}}
	p := store.Project{Slug: "p", ModelScope: "any"}
	if v.lacksOwnSeat(p, "worker") {
		t.Error("a seat is free")
	}
	v.free["s1"] = 0
	if !v.lacksOwnSeat(p, "worker") {
		t.Error("the only seat is taken")
	}
	if v.lacksOwnSeat(p, "reviewer") {
		t.Error("this role takes no seats")
	}
	v.free["s1"], v.elsewhere = 1, map[string]string{"s1": "mac"}
	if !v.lacksOwnSeat(p, "worker") {
		t.Error("the free seat is another node's")
	}
}
