// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"sync"
	"syscall"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/computer"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// busyComputer is what the pages say while the start gate is closed; the reason follows it.
const busyComputer = "AF starts the next step when this computer has room. "

// errBusyComputer is a start that the gate refused. Nothing was started, and the next tick tries again.
var errBusyComputer = errors.New("load gate closed")

// gateMemoryLasts is how long a refused start is shown. AF tries again far more often than that.
const gateMemoryLasts = time.Minute

// busyBeforeAway is how long the computer has to stay busy before its work goes to other nodes. A few checks fill the
// processors for seconds, and a job that has gone is away for many minutes.
const busyBeforeAway = time.Minute

// gateMemory remembers when the gate last kept something from starting, and why.
type gateMemory struct {
	mu   sync.Mutex
	shut time.Time
	why  string

	busySince, busySeen time.Time // the busy looks that followed each other without a free one
}

func (g *gateMemory) note(at time.Time, why string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.shut, g.why = at, why
}

// staysBusy notes a look that found the computer busy, and says whether it was busy at every look for busyBeforeAway.
func (g *gateMemory) staysBusy(now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.busySince.IsZero() || now.Sub(g.busySeen) >= busyBeforeAway {
		g.busySince = now
	}
	g.busySeen = now
	return now.Sub(g.busySince) >= busyBeforeAway
}

// hasRoom notes a look that found room.
func (g *gateMemory) hasRoom() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.busySince = time.Time{}
}

// shutLately is why something was kept from starting a short while ago, "" when nothing was.
func (g *gateMemory) shutLately(now time.Time) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if now.Sub(g.shut) >= gateMemoryLasts {
		return ""
	}
	return g.why
}

const gib = 1 << 30

// whyBusy says which limit of the owner is reached, "" when none is. What could not be measured limits nothing.
// Nothing that runs is stopped for it, except a command over a limit or the biggest command when memory gets short (guardMemory).
func whyBusy(set store.Settings, use computer.Use, freeDiskGB float64) string {
	if most := set.Tuned(store.TuneProcessors); use.Processors > float64(most) {
		return fmt.Sprintf("%.0f%% of the processors are in use, and the limit is %d%%.", use.Processors, most)
	}
	if shortOfMemory(set, use, 0) {
		return fmt.Sprintf("%.1f GB of memory are free. AF starts nothing new below %d GB.", float64(use.MemoryFree)/gib, set.Tuned(store.TuneMemoryFree))
	}
	if most := set.Tuned(store.TuneDiskBusy); use.Disk > float64(most) {
		return fmt.Sprintf("The disks are busy %.0f%% of the time, and the limit is %d%%.", use.Disk, most)
	}
	if freeDiskGB < float64(set.MinFreeSpaceGB) {
		return fmt.Sprintf("%.1f GB of disk space are free. AF starts nothing new below %d GB.", freeDiskGB, set.MinFreeSpaceGB)
	}
	return ""
}

// shortOfMemory says whether less memory is free than the owner keeps free, with extra bytes on top.
func shortOfMemory(set store.Settings, use computer.Use, extra uint64) bool {
	return use.MemoryTotal > 0 && use.MemoryFree < uint64(set.Tuned(store.TuneMemoryFree))*gib+extra
}

// Busy says why this computer starts nothing new now, "" when it may. The same answer decides whether it takes work
// from other nodes.
func (e *Engine) Busy(ctx context.Context) string { return e.busyWith(ctx, e.InUse()) }

// busyFor is Busy for one step. A model that is asked over the network works on another computer, so its step waits
// neither for processors nor for the disks here.
func (e *Engine) busyFor(ctx context.Context, backend string) string {
	use := e.InUse()
	if b, err := e.deps.Store.GetBackend(ctx, backend); err == nil && b.Hosted && !store.HostlessAPIType(b.APIType) {
		use.Processors, use.Disk = 0, 0
	}
	return e.busyWith(ctx, use)
}

func (e *Engine) busyWith(ctx context.Context, use computer.Use) string {
	if e.deps.LoadGate != nil {
		if e.deps.LoadGate(ctx) {
			return ""
		}
		return "It is busy with other work."
	}
	set, err := e.deps.Store.GetSettings(ctx)
	if err != nil {
		return ""
	}
	return whyBusy(set, use, freeDiskGB(cmp.Or(e.deps.DataDir, ".")))
}

// LoadGateOK says whether this computer may start something new now.
func (e *Engine) LoadGateOK(ctx context.Context) bool { return e.Busy(ctx) == "" }

// InUse is how much of this computer is in use now.
func (e *Engine) InUse() computer.Use { return e.deps.Meter.Now() }

// watchEvery is how often the computer is measured. Memory can run out within seconds.
const watchEvery = 2 * time.Second

// WatchComputer measures the computer until ctx ends, and keeps the memory free that the owner wants free.
func (e *Engine) WatchComputer(ctx context.Context) {
	for ctx.Err() == nil {
		e.deps.Meter.Measure(ctx)
		e.guardMemory(ctx)
		_ = pauseFor(ctx, watchEvery)
	}
}

// guardMemory enforces the memory limit: it ends the commands that went over it, and the biggest command when memory
// gets short.
func (e *Engine) guardMemory(ctx context.Context) {
	e.EnforceMemory(e.deps.Clock())
}

func freeDiskGB(path string) float64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0
	}
	return float64(st.Bavail) * float64(st.Bsize) / 1024 / 1024 / 1024
}
