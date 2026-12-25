package computer

import (
	"testing"
	"time"
)

func near(got, want float64) bool { return got > want-0.01 && got < want+0.01 }

func TestLinuxReadings(t *testing.T) {
	busy, all := linuxProcessors("cpu  40 10 30 100 20 0 5 5 7 7\ncpu0 1 2 3 4 5 6 7 8\n")
	if busy != 90 || all != 210 {
		t.Errorf("processors: %v of %v; waiting for a disk is no work, and guests are counted already", busy, all)
	}
	if busy, all := linuxProcessors("intr 1 2 3"); busy != 0 || all != 0 {
		t.Error("another line was taken for the processors")
	}
	if got := linuxDiskBusy(" 30875 5340 1819423 10663 266196 326101 51018833 244180 0 75534 267161 0 0"); got != 75534*time.Millisecond {
		t.Errorf("disk: %v", got)
	}
	free, total := linuxMemory("MemTotal: 9000 kB\nMemFree: 3 kB\nMemAvailable: 850 kB\n")
	if free != 850*1024 || total != 9000*1024 {
		t.Errorf("memory: %d of %d", free, total)
	}
}

func TestMacReadings(t *testing.T) {
	if got := macProcessors("      cpu    load average\n us sy id   1m   5m   15m\n 11  6 83  4.44 7.63 6.80\n 20  5 75  4.44 7.63 6.80\n"); !near(got, 25) {
		t.Errorf("processors: %v, want the last second's 25", got)
	}
	if got := macProcessors("iostat: no such thing"); got != Unknown {
		t.Errorf("no answer became %v", got)
	}
	ioreg := `{"Operations (Write)"=5,"Total Time (Read)"=1000,"Bytes (Read)"=7,"Total Time (Write)"=500} {"Total Time (Write)"=20}`
	if got := macDiskBusy(ioreg); got != 1520 {
		t.Errorf("disk: %d", got)
	}
	used, ok := macMemoryUsed("Mach Virtual Memory Statistics: (page size of 16384 bytes)\nPages free:  900.\nPages inactive: 500.\n" +
		"Pages wired down: 30.\nPages purgeable: 10.\nAnonymous pages: 100.\nPages occupied by compressor: 40.\n")
	if !ok || used != 160*16384 {
		t.Errorf("memory used: %d, %v", used, ok)
	}
	if _, ok := macMemoryUsed("vm_stat: denied"); ok {
		t.Error("no answer counted as a measurement")
	}
}

func TestSharesNeedTwoReadings(t *testing.T) {
	start := time.Now()
	first := counted{at: start, busy: 10, all: 100, diskBusy: time.Second}
	second := counted{at: start.Add(4 * time.Second), busy: 40, all: 200, diskBusy: 2 * time.Second}
	if processorShare(counted{}, first) != Unknown || diskShare(counted{}, first) != Unknown {
		t.Error("one reading says nothing yet")
	}
	if p, d := processorShare(first, second), diskShare(first, second); !near(p, 30) || !near(d, 25) {
		t.Errorf("processors %v, disk %v", p, d)
	}
	if got := diskShare(second, first); got != Unknown {
		t.Errorf("counters that went back gave %v", got)
	}
}

func TestOnePeakDecidesNothing(t *testing.T) {
	if got := smooth(20, 100); !near(got, 40) {
		t.Errorf("a peak made it %v", got)
	}
	if smooth(Unknown, 50) != 50 || smooth(50, Unknown) != Unknown {
		t.Error("the first reading counts as it is, and a missing one is missing")
	}
}

func TestThisComputerCanBeMeasured(t *testing.T) {
	m := NewMeter()
	if m.Now().Processors != Unknown || (*Meter)(nil).Now().Disk != Unknown {
		t.Error("nothing was measured yet")
	}
	m.Measure(t.Context())
	time.Sleep(50 * time.Millisecond)
	m.Measure(t.Context())
	got := m.Now()
	if got.Processors < 0 || got.Processors > 100 || got.MemoryTotal == 0 || got.MemoryFree == 0 || got.MemoryFree >= got.MemoryTotal {
		t.Errorf("this computer: %+v", got)
	}
	t.Logf("this computer: %+v", got)
}
