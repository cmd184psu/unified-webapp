// Package computer measures the computer AF runs on: how busy its processors and disks are, and how much memory is
// free. It counts what every program uses, not only AF.
package computer

import (
	"context"
	"sync"
	"time"
)

// Unknown is a share that could not be measured.
const Unknown = -1

// Use is how much of the computer is in use.
type Use struct {
	Processors  float64 `json:"processors"` // percent in use, Unknown when it could not be measured
	Disk        float64 `json:"disk"`       // percent of the time that the disks were busy, or Unknown
	MemoryFree  uint64  `json:"memory_free"`
	MemoryTotal uint64  `json:"memory_total"` // 0 when memory could not be measured
}

// counted is what a system has counted up so far. Two of them give the shares in between.
type counted struct {
	at       time.Time
	busy     float64 // processor time in use, on systems that count it
	all      float64 // processor time in use or not
	diskBusy time.Duration
}

// Meter measures again and again and remembers the last result. One goroutine measures; any may ask.
type Meter struct {
	before counted // only the one that measures uses it
	mu     sync.Mutex
	now    Use
}

// NewMeter is a meter that has not measured yet.
func NewMeter() *Meter { return &Meter{now: Use{Processors: Unknown, Disk: Unknown}} }

// Now is what was measured last. A meter that does not exist knows nothing.
func (m *Meter) Now() Use {
	if m == nil {
		return Use{Processors: Unknown, Disk: Unknown}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.now
}

// Set puts in a result, for tests.
func (m *Meter) Set(u Use) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = u
}

// Measure takes one more reading. It may take a second.
func (m *Meter) Measure(ctx context.Context) {
	reading, processors := measure(ctx, m.before)
	disk := diskShare(m.before, reading)
	free, total := Memory(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = Use{Processors: smooth(m.now.Processors, processors), Disk: smooth(m.now.Disk, disk), MemoryFree: free, MemoryTotal: total}
	m.before = reading
}

// processorShare is how busy the processors were between two readings of a system that counts it.
func processorShare(before, now counted) float64 {
	if before.at.IsZero() || now.all <= before.all {
		return Unknown
	}
	return percent((now.busy - before.busy) / (now.all - before.all))
}

// diskShare is how busy the disks were between two readings.
func diskShare(before, now counted) float64 {
	if before.at.IsZero() || now.diskBusy == 0 || now.diskBusy < before.diskBusy || !now.at.After(before.at) {
		return Unknown
	}
	return percent(float64(now.diskBusy-before.diskBusy) / float64(now.at.Sub(before.at)))
}

func percent(share float64) float64 { return 100 * min(max(share, 0), 1) }

// smooth lets a new reading count for a quarter, so that one short peak decides nothing.
func smooth(before, now float64) float64 {
	if before == Unknown || now == Unknown {
		return now
	}
	return (3*before + now) / 4
}
