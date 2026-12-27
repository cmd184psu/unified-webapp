package computer

import (
	"strconv"
	"strings"
)

// The readers of process memory. They are apart from the reading itself, so that each is tested everywhere.

// macProcessTreeMemory sums MEMORY_BYTES for rootPID and every descendant in macOS process tree output.
// Input lines are "PID PPID MEMORY_BYTES".
func macProcessTreeMemory(output string, rootPID int) uint64 {
	return processTreeMemory(output, rootPID)
}

// linuxProcessTreeMemory sums MEMORY_BYTES for rootPID and every descendant in Linux process tree output.
// Input lines are "PID PPID MEMORY_BYTES".
func linuxProcessTreeMemory(output string, rootPID int) uint64 {
	return processTreeMemory(output, rootPID)
}

// processTreeMemory sums MEMORY_BYTES for rootPID and every transitive descendant found by PPID.
func processTreeMemory(output string, rootPID int) uint64 {
	memByPID := map[int]uint64{}
	children := map[int][]int{}
	parsed := false
	for line := range strings.SplitSeq(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 {
			continue
		}
		pid, err1 := strconv.Atoi(fields[0])
		ppid, err2 := strconv.Atoi(fields[1])
		mem, err3 := strconv.ParseUint(fields[2], 10, 64)
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		memByPID[pid] = mem
		children[ppid] = append(children[ppid], pid)
		parsed = true
	}
	if !parsed {
		return 0
	}
	var total uint64
	seen := map[int]bool{}
	stack := []int{rootPID}
	for len(stack) > 0 {
		pid := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[pid] {
			continue
		}
		seen[pid] = true
		total += memByPID[pid]
		for _, child := range children[pid] {
			if !seen[child] {
				stack = append(stack, child)
			}
		}
	}
	return total
}

// macProcessFootprint parses macOS footprint output, including compressed memory.
func macProcessFootprint(text string) uint64 {
	for line := range strings.SplitSeq(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if value, ok := strings.CutPrefix(trimmed, "phys_footprint:"); ok {
			if n, ok := macProcessSize(strings.TrimSpace(value), text); ok {
				return n
			}
		}
	}
	for line := range strings.SplitSeq(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.Contains(trimmed, "Footprint:") {
			_, after, ok := strings.Cut(trimmed, "Footprint:")
			if !ok {
				continue
			}
			// Drop a trailing parenthetical such as "(16384 bytes per page)".
			value := after
			if idx := strings.Index(value, "("); idx >= 0 {
				value = value[:idx]
			}
			if n, ok := macProcessSize(strings.TrimSpace(value), text); ok {
				return n
			}
		}
	}
	return 0
}

// macProcessSize converts a number plus unit into bytes.
func macProcessSize(value, text string) (uint64, bool) {
	fields := strings.Fields(value)
	if len(fields) < 2 {
		return 0, false
	}
	number, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0, false
	}
	unit := strings.ToUpper(strings.TrimSuffix(fields[1], ","))
	factor := 0.0
	switch unit {
	case "B":
		factor = 1
	case "KB", "K":
		factor = 1024
	case "MB", "M":
		factor = 1024 * 1024
	case "GB", "G":
		factor = 1024 * 1024 * 1024
	case "TB", "T":
		factor = 1024 * 1024 * 1024 * 1024
	case "PAGES", "PAGE":
		pageSize := macProcessPageSize(text)
		if pageSize == 0 {
			return 0, false
		}
		factor = float64(pageSize)
	}
	if factor == 0 {
		return 0, false
	}
	return uint64(number * factor), true
}

// macProcessPageSize finds the page size reported by macOS footprint output.
func macProcessPageSize(text string) uint64 {
	for line := range strings.SplitSeq(text, "\n") {
		if idx := strings.Index(line, "bytes per page"); idx >= 0 {
			// Walk back to the number before "bytes".
			part := line[:idx]
			fields := strings.Fields(part)
			if len(fields) > 0 {
				if n, err := strconv.ParseUint(fields[len(fields)-1], 10, 64); err == nil {
					return n
				}
			}
		}
	}
	return 0
}

// linuxProcessStatus parses /proc/PID/status text, including VmSwap.
func linuxProcessStatus(text string) uint64 {
	var total uint64
	parsed := false
	for line := range strings.SplitSeq(text, "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if name != "VmRSS" && name != "VmSwap" {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		n, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			continue
		}
		factor := uint64(1024)
		if len(fields) > 1 {
			switch strings.ToUpper(fields[1]) {
			case "B":
				factor = 1
			case "KB", "KIB":
				factor = 1024
			case "MB", "MIB":
				factor = 1024 * 1024
			}
		}
		total += n * factor
		parsed = true
	}
	if !parsed {
		return 0
	}
	return total
}
