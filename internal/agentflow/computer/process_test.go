package computer

import "testing"

func TestProcessTreeIncludesDescendants(t *testing.T) {
	output := "10 0 100\n11 10 200\n12 11 300\n"
	if got := macProcessTreeMemory(output, 10); got != 600 {
		t.Errorf("mac tree: got %d, want 600", got)
	}
	if got := linuxProcessTreeMemory(output, 10); got != 600 {
		t.Errorf("linux tree: got %d, want 600", got)
	}
	if got := macProcessTreeMemory("not a number", 10); got != 0 {
		t.Errorf("unreadable mac output: got %d, want 0", got)
	}
	if got := linuxProcessTreeMemory("", 10); got != 0 {
		t.Errorf("empty linux output: got %d, want 0", got)
	}
}

func TestProcessMemoryIncludesCompressed(t *testing.T) {
	macText := "bash [1]: 64-bit    Footprint: 1312 KB (16384 bytes per page)\n" +
		"Auxiliary data:\n    phys_footprint: 1328 KB\n    phys_footprint_peak: 1328 KB\n"
	if got := macProcessFootprint(macText); got != 1328*1024 {
		t.Errorf("mac footprint: got %d, want %d", got, 1328*1024)
	}
	linuxText := "Name:   bash\nVmRSS:     100 kB\nVmSwap:     50 kB\n"
	if got := linuxProcessStatus(linuxText); got != 150*1024 {
		t.Errorf("linux status: got %d, want %d", got, 150*1024)
	}
}

func TestOnlyStartedProcessesMeasured(t *testing.T) {
	output := "10 0 100\n11 10 200\n20 0 999\n"
	if got := macProcessTreeMemory(output, 10); got != 300 {
		t.Errorf("mac tree: got %d, want 300", got)
	}
	if got := linuxProcessTreeMemory(output, 10); got != 300 {
		t.Errorf("linux tree: got %d, want 300", got)
	}
}
