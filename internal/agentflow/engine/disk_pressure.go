// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

// giB is 1024^3. min_free_space_gb and the pressure thresholds use this unit.
const giB int64 = 1024 * 1024 * 1024

const (
	// Pressure pruning starts at or below this much free space.
	diskPressurePruneGiB = 35
	// Warning starts at or below this much free space.
	diskPressureWarnGiB = 30
	// Admission stops at or below this much free space while pruning is enabled.
	diskPressureAdmitGiB = 25
)

// gbToBytes converts a gibibyte count the way MinFreeSpaceBytes does.
func gbToBytes(gb int) int64 { return int64(gb) * giB }

// DiskThresholds is the free-space policy for one settings snapshot.
// Prune, Warn, and Admit are inclusive when Enabled: a free-byte count equal
// to the boundary is already inside that band. When Enabled is false, Prune
// and Warn are zero and Admit is the configured legacy minimum; admission
// then pauses only while free bytes are strictly below Admit, which is the
// existing dispatch guard.
type DiskThresholds struct {
	Enabled bool
	Prune   int64
	Warn    int64
	Admit   int64
}

// DiskPressureThresholds computes the pressure policy from the configured
// legacy minimum, in GiB, and whether pressure pruning is enabled.
// A minimum above 25 GiB becomes the admission stop, and the warning and
// prune lines rise by the same number of GiB so the 5 GiB gaps stay.
func DiskPressureThresholds(minFreeGB int, enabled bool) DiskThresholds {
	if !enabled {
		return DiskThresholds{Admit: gbToBytes(minFreeGB)}
	}
	pruneGB := diskPressurePruneGiB
	warnGB := diskPressureWarnGiB
	admitGB := diskPressureAdmitGiB
	if minFreeGB > diskPressureAdmitGiB {
		margin := minFreeGB - diskPressureAdmitGiB
		pruneGB += margin
		warnGB += margin
		admitGB += margin
	}
	return DiskThresholds{
		Enabled: true,
		Prune:   gbToBytes(pruneGB),
		Warn:    gbToBytes(warnGB),
		Admit:   gbToBytes(admitGB),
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
// Enabled policy is inclusive. The disabled policy is the legacy guard:
// free space strictly below the configured minimum.
func (t DiskThresholds) AdmissionPaused(free int64) bool {
	if !t.Enabled {
		return free < t.Admit
	}
	return free <= t.Admit
}
