// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/computer"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestTheOwnersLimits(t *testing.T) {
	calm := computer.Use{Processors: 20, Disk: 5, MemoryFree: 8 * gib, MemoryTotal: 24 * gib}
	cases := []struct {
		name   string
		change func(*computer.Use)
		disk   float64
		says   string
	}{
		{"calm", func(*computer.Use) {}, 100, ""},
		{"processors at the limit", func(u *computer.Use) { u.Processors = 75 }, 100, ""},
		{"processors", func(u *computer.Use) { u.Processors = 82.4 }, 100, "82% of the processors are in use, and the limit is 75%."},
		{"memory", func(u *computer.Use) { u.MemoryFree = 3*gib - 1 }, 100, "3.0 GB of memory are free. AF starts nothing new below 3 GB."},
		{"disk", func(u *computer.Use) { u.Disk = 90 }, 100, "The disks are busy 90% of the time, and the limit is 60%."},
		{"disk space", func(*computer.Use) {}, 19.6, "19.6 GB of disk space are free. AF starts nothing new below 20 GB."},
		{"nothing could be measured", func(u *computer.Use) { *u = (*computer.Meter)(nil).Now() }, 100, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			use := calm
			c.change(&use)
			if got := whyBusy(store.Settings{MinFreeSpaceGB: 20}, use, c.disk); got != c.says {
				t.Fatalf("says %q, want %q", got, c.says)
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
		d.Meter = computer.NewMeter()
	}
	h.start()
	defer h.closeAll()
	ctx := context.Background()
	h.eng.deps.Meter.Set(computer.Use{Processors: 50, Disk: 5, MemoryFree: 8 * gib, MemoryTotal: 24 * gib})
	if err := h.st.UpdateSettings(ctx, "tester", map[string]string{"min_free_space_gb": "1"}); err != nil {
		t.Fatal(err)
	}
	if why := h.eng.Busy(ctx); why != "" {
		t.Fatalf("a calm computer is busy: %s", why)
	}
	for key, value := range map[string]string{"processors_most": "40", "min_free_mem_gb": "9", "disk_busy_most": "5"} {
		if err := h.st.UpdateSettings(ctx, "tester", map[string]string{key: value}); err != nil {
			t.Fatal(err)
		}
	}
	if h.eng.LoadGateOK(ctx) {
		t.Fatal("the limits of the owner are not read")
	}
}

// A review by a model on the network is no work for this computer; it waits for memory only.
func TestAModelOnTheNetworkDoesNotWaitForProcessors(t *testing.T) {
	h := newHarness(t)
	h.tweak = func(d *Deps) {
		d.LoadGate = nil // the real gate
		d.Meter = computer.NewMeter()
	}
	h.start()
	defer h.closeAll()
	ctx := context.Background()
	for name, hosted := range map[string]bool{"cloud": true, "here": false} {
		b := h.backend(name, 1)
		b.Hosted = hosted
		if err := h.st.CreateBackend(ctx, "t", b); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.st.UpdateSettings(ctx, "tester", map[string]string{"min_free_space_gb": "1"}); err != nil {
		t.Fatal(err)
	}
	full := computer.Use{Processors: 100, Disk: 100, MemoryFree: 8 * gib, MemoryTotal: 24 * gib}
	h.eng.deps.Meter.Set(full)
	if why := h.eng.busyFor(ctx, "cloud"); why != "" {
		t.Errorf("a model on the network waits: %s", why)
	}
	if h.eng.busyFor(ctx, "here") == "" || h.eng.busyFor(ctx, "verify") == "" {
		t.Error("work of this computer starts although it is full")
	}
	full.MemoryFree = gib
	h.eng.deps.Meter.Set(full)
	if h.eng.busyFor(ctx, "cloud") == "" {
		t.Error("a step starts although memory is short")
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
		return err == nil && v.Waiting == busyComputer+"It is busy with other work."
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
	if g.shutLately(now) != "" {
		t.Error("a gate that never refused is not shut")
	}
	g.note(now, "busy")
	if g.shutLately(now.Add(gateMemoryLasts/2)) != "busy" || g.shutLately(now.Add(2*gateMemoryLasts)) != "" {
		t.Error("a refusal counts for a short while only")
	}
	g.note(now, "")
	if g.shutLately(now) != "" {
		t.Error("the gate opened since")
	}
}

// stalledItems counts the builds that the owner is told stand still.
func stalledItems(t *testing.T, e *Engine) int {
	t.Helper()
	items, err := e.Attention(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, item := range items {
		if item.Kind == "stalled" {
			n++
		}
	}
	return n
}

// A full computer is one thing to tell the owner. Every build that waits for it is not another one.
func TestABuildThatWaitsForTheComputerIsNotStalled(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:1])
	c.setLimits(map[string]string{"stall_minutes": "3"})
	running := model.RunRunning
	if _, err := c.st.UpdateEffort(ctx, "tester", c.effort, store.EffortPatch{Status: obsoletePtrStatus(model.EffortRunning), RunState: &running}); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.noteEffort(ctx, "tester", "test.activity", c.effort, nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(time.Hour)
	c.eng.deps.Clock = func() time.Time { return now }
	gate := &switchedGate{}
	c.eng.deps.LoadGate = gate.allows
	c.pass()
	if n := stalledItems(t, c.eng); n != 0 {
		t.Errorf("%d builds are called stalled while the computer is busy, want 0", n)
	}
	gate.open.Store(true)
	now = now.Add(2 * gateMemoryLasts)
	if n := stalledItems(t, c.eng); n != 1 {
		t.Errorf("%d builds are called stalled although the computer has room, want 1", n)
	}
}

// Two checks fill a small computer for some seconds. That sends no job of many minutes to another node.
func TestOnlyAComputerThatStaysBusySendsItsWorkAway(t *testing.T) {
	var g gateMemory
	now := time.Now()
	if g.staysBusy(now) || g.staysBusy(now.Add(busyBeforeAway/2)) {
		t.Error("a short peak sends work away")
	}
	if !g.staysBusy(now.Add(busyBeforeAway)) {
		t.Error("a computer that stays busy keeps its work")
	}
	g.hasRoom()
	if g.staysBusy(now.Add(busyBeforeAway + time.Second)) {
		t.Error("the peak before the room still counts")
	}
	if later := now.Add(5 * busyBeforeAway); g.staysBusy(later) {
		t.Error("a peak of some minutes ago counts, with no look in between")
	}
}
