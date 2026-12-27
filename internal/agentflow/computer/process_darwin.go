package computer

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// ProcessTreeMemory measures the memory of the process tree rooted at rootPID on macOS.
func ProcessTreeMemory(rootPID int) uint64 {
	output, err := exec.Command("/bin/ps", "-axo", "pid=,ppid=").Output()
	if err != nil {
		return 0
	}

	ppidOf := map[int]int{}
	for line := range strings.SplitSeq(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pid, err1 := strconv.Atoi(fields[0])
		ppid, err2 := strconv.Atoi(fields[1])
		if err1 != nil || err2 != nil {
			continue
		}
		ppidOf[pid] = ppid
	}

	// Only the root and its descendants are ever measured.
	inTree := map[int]bool{rootPID: true}
	changed := true
	for changed {
		changed = false
		for pid, ppid := range ppidOf {
			if inTree[ppid] && !inTree[pid] {
				inTree[pid] = true
				changed = true
			}
		}
	}

	var b strings.Builder
	for pid := range inTree {
		ppid := ppidOf[pid]
		memory := uint64(0)
		if text, err := exec.Command("/usr/bin/footprint", strconv.Itoa(pid)).Output(); err == nil {
			memory = macProcessFootprint(string(text))
		}
		fmt.Fprintf(&b, "%d %d %d\n", pid, ppid, memory)
	}

	return macProcessTreeMemory(b.String(), rootPID)
}
