package api

import "testing"

func TestPeerCapacityParsersDistinguishZeroAndUnknown(t *testing.T) {
	for _, input := range []string{"", "unavailable", "NaN", "-1", "+Inf"} {
		if got := parseHostLoad(input); got != nil {
			t.Errorf("load for %q = %v, want unknown", input, *got)
		}
	}
	if got := parseHostLoad("{ 0.00 1.20 1.00 }"); got == nil || *got != 0 {
		t.Fatal("valid zero load must be distinguishable from unavailable load")
	}
	if got := parseHostLoad("7.25 2.00 1.00 2/110 33"); got == nil || *got != 7.25 {
		t.Fatal("Linux load sample did not parse")
	}
	available, total := parseLinuxMemory("MemTotal: 9000 kB\nMemFree: 3 kB\nMemAvailable: 850 kB\n")
	if available == nil || *available != 850*1024 || total == nil || *total != 9000*1024 {
		t.Fatal("expected Linux total and MemAvailable in bytes")
	}
	if missing, _ := parseLinuxMemory("MemTotal: 9000 kB\nMemFree: 3 kB\n"); missing != nil {
		t.Fatal("MemFree alone is not MemAvailable")
	}
	darwin := "Mach Virtual Memory Statistics: (page size of 16384 bytes)\n" +
		"Pages free: 10.\nPages inactive: 20.\nPages speculative: 2.\nPages purgeable: 7.\n"
	if got := parseDarwinMemory(darwin); got == nil || *got != 32*16384 {
		t.Fatal("Darwin headroom must not double count purgeable pages")
	}
	if got := parseDarwinMemory("Mach Virtual Memory Statistics: (page size of 16384 bytes)\nPages free: 10.\n"); got != nil {
		t.Fatal("partial Darwin sample must remain unknown")
	}
	if total := parseDarwinMemoryTotal("Primary memory available: 24.00 gigabytes\n"); total == nil || *total != 24<<30 {
		t.Fatal("Darwin fallback memory total did not parse")
	}
	if total := parseDarwinMemoryTotal("Primary memory available: NaN gigabytes\n"); total != nil {
		t.Fatal("invalid Darwin fallback memory must remain unknown")
	}
}
