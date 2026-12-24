// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestGateOpen(t *testing.T) {
	cases := []struct {
		name  string
		cap   int
		mem   int
		disk  int
		m     GateMetrics
		opens bool
	}{
		{"idle", 15, 2, 20, GateMetrics{Load1m: 1, Cores: 8, FreeMemGB: 8, FreeDiskGB: 100}, true},
		{"load over 1.5x cores", 15, 2, 20, GateMetrics{Load1m: 12.1, Cores: 8, FreeMemGB: 8, FreeDiskGB: 100}, false},
		{"load at the cap", 15, 2, 20, GateMetrics{Load1m: 12, Cores: 8, FreeMemGB: 8, FreeDiskGB: 100}, true},
		{"custom cap", 20, 2, 20, GateMetrics{Load1m: 15, Cores: 8, FreeMemGB: 8, FreeDiskGB: 100}, true},
		{"memory floor", 15, 4, 20, GateMetrics{Load1m: 1, Cores: 8, FreeMemGB: 3.9, FreeDiskGB: 100}, false},
		{"disk floor", 15, 2, 20, GateMetrics{Load1m: 1, Cores: 8, FreeMemGB: 8, FreeDiskGB: 19}, false},
		{"zero limits off", 0, 0, 0, GateMetrics{Load1m: 1, Cores: 8, FreeMemGB: 0.1, FreeDiskGB: 0.1}, true},
		{"zero cap falls back to 1.5x", 0, 0, 0, GateMetrics{Load1m: 13, Cores: 8, FreeMemGB: 8, FreeDiskGB: 100}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := GateOpen(c.cap, c.mem, c.disk, c.m); got != c.opens {
				t.Fatalf("GateOpen = %v, want %v", got, c.opens)
			}
		})
	}
}

// TestSubmitRefusesClosedGate is the wiring: a closed gate refuses a stage
// before a stage row or lane job exists, so nothing half-starts.
func TestSubmitRefusesClosedGate(t *testing.T) {
	h := newHarness(t)
	h.tweak = func(d *Deps) {
		d.LoadGate = func(context.Context) bool { return false }
	}
	h.start()
	defer h.closeAll()
	h.backend("gpu", 1)
	if _, _, err := h.eng.Submit(context.Background(), "gpu-1",
		store.StageSpec{Role: "worker", Backend: "gpu", Model: "m1"},
		StagePayload{}); err == nil {
		t.Fatal("Submit started a stage with the gate closed")
	}
	open, err := h.st.OpenStages(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 0 {
		t.Fatalf("stages = %+v, want none", open)
	}
}

func TestLoadGateReadsTheSettings(t *testing.T) {
	h := newHarness(t)
	h.tweak = func(d *Deps) {
		d.LoadGate = nil // the real gate
	}
	h.start()
	defer h.closeAll()
	ctx := context.Background()
	// Generous limits open the gate on any machine this test runs on; a memory
	// floor far above the host must close it, which proves the settings are
	// read rather than hardcoded.
	if err := h.st.UpdateSettings(ctx, "tester", map[string]string{
		"load_cap_tenths":   "100",
		"min_free_mem_gb":   "1",
		"min_free_space_gb": "1",
	}); err != nil {
		t.Fatal(err)
	}
	if !h.eng.LoadGateOK(ctx) {
		t.Fatalf("gate closed with generous limits: %+v", h.eng.GateMetrics())
	}
	if err := h.st.UpdateSettings(ctx, "tester", map[string]string{"min_free_mem_gb": "10000"}); err != nil {
		t.Fatal(err)
	}
	if h.eng.LoadGateOK(ctx) {
		t.Fatalf("gate open with a 10000 GiB memory floor: %+v", h.eng.GateMetrics())
	}
}

// switchedGate is a start gate that the test opens and closes.
type switchedGate struct{ open atomic.Bool }

func (g *switchedGate) allows(context.Context) bool { return g.open.Load() }

func (g *switchedGate) install(d *Deps) { d.LoadGate = g.allows }

// While the computer is busy with other things AF starts nothing new, and says so instead of staying silent.
func TestABusyComputerIsNamedWhileNothingStarts(t *testing.T) {
	ctx := context.Background()
	fastPoll(t)
	gate := &switchedGate{}
	h := newHarness(t)
	h.tweak = gate.install
	h.start()
	f := seedPlanFix(t, h, bareRepo(t))
	f.standardPool()
	f.saveFRD(loanFRD)
	f.fake.Script(rolePlanner, runner.Step{Reply: loanPlan})
	f.fake.Script(rolePlanReviewer, runner.Step{Reply: approveReply})
	f.plan()
	waitFor(t, "the page to name the busy computer", func() bool {
		v, err := f.eng.BuildView(ctx, f.slug, f.effort)
		return err == nil && v.Waiting == busyComputer
	})
	gate.open.Store(true)
	if err := f.eng.AdvancePlans(ctx); err != nil { // what the next tick does
		t.Fatal(err)
	}
	waitFor(t, "the build to start once there is room", func() bool { return f.eng.Runs().State(f.slug) == model.RunRunning })
}

// A build between two steps says the same, but only while AF is being kept from starting.
func TestABuildNamesTheBusyComputer(t *testing.T) {
	now := time.Now()
	var g gateMemory
	if g.shutLately(now) {
		t.Error("a gate that never refused is not shut")
	}
	g.note(now, false)
	if !g.shutLately(now.Add(gateMemoryLasts/2)) || g.shutLately(now.Add(2*gateMemoryLasts)) {
		t.Error("a refusal counts for a short while only")
	}
	g.note(now, true)
	if g.shutLately(now) {
		t.Error("the gate opened since")
	}
}
