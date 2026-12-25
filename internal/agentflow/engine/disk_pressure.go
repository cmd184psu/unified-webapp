// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

// The owner sets how much of the disk stays free (min_free_space_gb). At that line AF starts nothing new. A little
// above it AF warns, and above that it makes room.

// giB is 1024^3.
const giB int64 = 1024 * 1024 * 1024

// How far above the owner's line AF warns and makes room, in GiB.
const (
	diskWarnAbove  = 5
	diskPruneAbove = 10
)

// gbToBytes converts a gibibyte count the way MinFreeSpaceBytes does.
func gbToBytes(gb int) int64 { return int64(gb) * giB }

// DiskThresholds is the free-space policy for one settings snapshot.
// Prune, Warn, and Admit are inclusive when Enabled: a free-byte count equal
// to the boundary is already inside that band. When Enabled is false, Prune
// and Warn are zero, and admission pauses only while free bytes are strictly below Admit.
type DiskThresholds struct {
	Enabled bool
	Prune   int64
	Warn    int64
	Admit   int64
}

// DiskPressureThresholds computes the policy from what stays free, in GiB, and whether AF makes room itself.
func DiskPressureThresholds(minFreeGB int, enabled bool) DiskThresholds {
	if !enabled {
		return DiskThresholds{Admit: gbToBytes(minFreeGB)}
	}
	return DiskThresholds{
		Enabled: true,
		Prune:   gbToBytes(minFreeGB + diskPruneAbove),
		Warn:    gbToBytes(minFreeGB + diskWarnAbove),
		Admit:   gbToBytes(minFreeGB),
	}
}

// Reclaiming reports whether free bytes are at or below the prune line.
func (t DiskThresholds) Reclaiming(free int64) bool {
	return t.Enabled && free <= t.Prune
}

// Warning reports whether free bytes are at or below the warning line.
func (t DiskThresholds) Warning(free int64) bool {
	return t.Enabled && free <= t.Warn
}

// AdmissionPaused reports whether a new stage must wait.
func (t DiskThresholds) AdmissionPaused(free int64) bool {
	if !t.Enabled {
		return free < t.Admit
	}
	return free <= t.Admit
}
