package engine

import (
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestAProviderSwitchedOffHereGetsNoWork(t *testing.T) {
	v := limitView("home-1")
	v.snap.Backends = append(v.snap.Backends, store.Backend{Name: "beam-key", APIType: "openai_compatible", Slots: 2, Models: []store.BackendModel{{Model: "Beam-1.0"}}})
	v.free["beam-key"] = 2
	c := store.Candidate{Backend: "beam-key", Model: "Beam-1.0", Role: "worker"}
	if why := skipReason(v, store.Project{}, c, true); why != "" {
		t.Fatalf("a provider that is on is skipped: %s", why)
	}
	v.snap.Settings.ProvidersOff = map[string]bool{"beam-key": true}
	if why := skipReason(v, store.Project{}, c, true); !strings.Contains(why, "switched off on this computer") {
		t.Errorf("a provider that is off: %q", why)
	}
}
