package computer

import (
	"strconv"
	"strings"
	"time"
)

// The readers of what the systems print. They are apart from the reading itself, so that each is tested everywhere.

// linuxProcessors reads the first line of /proc/stat: the time spent in user, nice, system, idle, iowait, irq,
// softirq and steal. Waiting for a disk is not work.
func linuxProcessors(stat string) (busy, all float64) {
	line, _, _ := strings.Cut(stat, "\n")
	fields := strings.Fields(line)
	if len(fields) < 6 || fields[0] != "cpu" {
		return 0, 0
	}
	for i, field := range fields[1:min(len(fields), 9)] {
		n, err := strconv.ParseFloat(field, 64)
		if err != nil {
			return 0, 0
		}
		all += n
		if i != 3 && i != 4 {
			busy += n
		}
	}
	return busy, all
}

// linuxDiskBusy reads a disk's own stat file: its tenth number is the milliseconds in which it had something to do.
func linuxDiskBusy(stat string) time.Duration {
	fields := strings.Fields(stat)
	if len(fields) < 10 {
		return 0
	}
	n, err := strconv.ParseInt(fields[9], 10, 64)
	if err != nil {
		return 0
	}
	return time.Duration(n) * time.Millisecond
}

// linuxMemory reads /proc/meminfo.
func linuxMemory(meminfo string) (free, total uint64) {
	for line := range strings.SplitSeq(meminfo, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[2] != "kB" {
			continue
		}
		n, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemAvailable:":
			free = n * 1024
		case "MemTotal:":
			total = n * 1024
		}
	}
	return free, total
}

// macProcessors reads what iostat prints for its last second: the shares of user, system and idle time.
func macProcessors(iostat string) float64 {
	lines := strings.Split(strings.TrimSpace(iostat), "\n")
	fields := strings.Fields(lines[len(lines)-1])
	if len(fields) < 3 {
		return Unknown
	}
	idle, err := strconv.ParseFloat(fields[2], 64)
	if err != nil {
		return Unknown
	}
	return percent(1 - idle/100)
}

// macDiskBusy adds up the time that ioreg says the disks spent reading and writing, in nanoseconds.
func macDiskBusy(ioreg string) time.Duration {
	var sum time.Duration
	for _, name := range []string{`"Total Time (Read)"=`, `"Total Time (Write)"=`} {
		parts := strings.Split(ioreg, name)
		for _, part := range parts[1:] {
			digits, _, _ := strings.Cut(strings.ReplaceAll(part, "}", ","), ",")
			if n, err := strconv.ParseInt(digits, 10, 64); err == nil {
				sum += time.Duration(n)
			}
		}
	}
	return sum
}

// macMemoryUsed reads what vm_stat prints: the memory that programs hold, that the system holds and that is taken by
// compressed memory. The rest is free or can be freed at once. This is also how Activity Monitor counts.
func macMemoryUsed(vmStat string) (used uint64, ok bool) {
	header, lines, _ := strings.Cut(vmStat, "\n")
	_, page, _ := strings.Cut(header, "page size of ")
	page, _, _ = strings.Cut(page, " ")
	size, err := strconv.ParseUint(page, 10, 64)
	if err != nil {
		return 0, false
	}
	pages := map[string]uint64{}
	for line := range strings.SplitSeq(lines, "\n") {
		name, value, _ := strings.Cut(line, ":")
		if n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(value), "."), 10, 64); err == nil {
			pages[name] = n
		}
	}
	programs, system, compressed := pages["Anonymous pages"], pages["Pages wired down"], pages["Pages occupied by compressor"]
	if programs == 0 || system == 0 {
		return 0, false
	}
	return (programs - min(programs, pages["Pages purgeable"]) + system + compressed) * size, true
}
