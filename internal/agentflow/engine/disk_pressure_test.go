package engine

import "testing"

func TestDiskPressureThresholds(t *testing.T) {
	const gib int64 = 1024 * 1024 * 1024

	t.Run("enabled defaults", func(t *testing.T) {
		p := DiskPressureThresholds(20, true)
		if !p.Enabled || p.Prune != 35*gib || p.Warn != 30*gib || p.Admit != 25*gib {
			t.Fatalf("thresholds = %+v", p)
		}
		// A configured minimum of exactly 25 GiB does not raise the lines.
		same := DiskPressureThresholds(25, true)
		if same.Prune != p.Prune || same.Warn != p.Warn || same.Admit != p.Admit {
			t.Fatalf("minimum of 25 raised thresholds: %+v", same)
		}
		checkBands(t, p, []diskBand{
			{35*gib - 1, true, false, false},
			{35 * gib, true, false, false},
			{35*gib + 1, false, false, false},
			{30*gib - 1, true, true, false},
			{30 * gib, true, true, false},
			{30*gib + 1, true, false, false},
			{25*gib - 1, true, true, true},
			{25 * gib, true, true, true},
			{25*gib + 1, true, true, false},
		})
	})

	t.Run("disabled", func(t *testing.T) {
		p := DiskPressureThresholds(20, false)
		if p.Enabled || p.Prune != 0 || p.Warn != 0 || p.Admit != 20*gib {
			t.Fatalf("disabled thresholds = %+v", p)
		}
		checkBands(t, p, []diskBand{
			{20*gib + 1, false, false, false},
			{20 * gib, false, false, false},
			{20*gib - 1, false, false, true},
			// The enabled 25/30/35 lines do not apply.
			{25 * gib, false, false, false},
			{0, false, false, true},
		})

		high := DiskPressureThresholds(40, false)
		if high.Enabled || high.Prune != 0 || high.Warn != 0 || high.Admit != 40*gib {
			t.Fatalf("disabled high minimum = %+v", high)
		}
		checkBands(t, high, []diskBand{
			{40 * gib, false, false, false},
			{40*gib - 1, false, false, true},
			{25 * gib, false, false, true},
		})
	})

	t.Run("higher legacy minimum", func(t *testing.T) {
		// 26 GiB is one above 25, so every line moves up by 1 GiB.
		p := DiskPressureThresholds(26, true)
		if !p.Enabled || p.Prune != 36*gib || p.Warn != 31*gib || p.Admit != 26*gib {
			t.Fatalf("raised thresholds = %+v", p)
		}
		checkBands(t, p, []diskBand{
			{36*gib - 1, true, false, false},
			{36 * gib, true, false, false},
			{36*gib + 1, false, false, false},
			{31*gib - 1, true, true, false},
			{31 * gib, true, true, false},
			{31*gib + 1, true, false, false},
			{26*gib - 1, true, true, true},
			{26 * gib, true, true, true},
			{26*gib + 1, true, true, false},
		})
	})
}

// diskBand is free bytes and the expected reclaim, warning, and admission flags.
type diskBand struct {
	free    int64
	reclaim bool
	warn    bool
	admit   bool
}

func checkBands(t *testing.T, p DiskThresholds, bands []diskBand) {
	t.Helper()
	for _, b := range bands {
		if got := p.Reclaiming(b.free); got != b.reclaim {
			t.Errorf("free %d reclaim = %v, want %v", b.free, got, b.reclaim)
		}
		if got := p.Warning(b.free); got != b.warn {
			t.Errorf("free %d warning = %v, want %v", b.free, got, b.warn)
		}
		if got := p.AdmissionPaused(b.free); got != b.admit {
			t.Errorf("free %d admission paused = %v, want %v", b.free, got, b.admit)
		}
	}
}
