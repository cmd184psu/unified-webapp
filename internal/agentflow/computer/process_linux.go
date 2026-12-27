package computer

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// ProcessTreeMemory measures the memory of the process tree rooted at rootPID on Linux.
// It reads process memory (including compressed/swap pages) only for processes AF started
// (the tree rooted at rootPID), enumerates descendants, and sums via linuxProcessTreeMemory.
func ProcessTreeMemory(rootPID int) uint64 {
	// First pass: collect PPID for every process (cheap, no memory measurement).
	ppidOf := map[int]int{}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		data, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		s := string(data)
		idx := strings.LastIndex(s, ")")
		if idx < 0 {
			continue
		}
		fields := strings.Fields(s[idx+1:])
		if len(fields) < 2 {
			continue
		}
		ppid, err := strconv.Atoi(fields[1])
		if err != nil {
			continue
		}
		ppidOf[pid] = ppid
	}

	// Enumerate descendants of rootPID.
	children := map[int][]int{}
	for pid, ppid := range ppidOf {
		children[ppid] = append(children[ppid], pid)
	}
	descendants := map[int]bool{rootPID: true}
	stack := []int{rootPID}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, c := range children[cur] {
			if !descendants[c] {
				descendants[c] = true
				stack = append(stack, c)
			}
		}
	}

	// Second pass: measure memory only for descendants.
	var lines []string
	for pid := range descendants {
		data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
		if err != nil {
			continue
		}
		mem := linuxProcessStatus(string(data))
		ppid := ppidOf[pid]
		lines = append(lines, fmt.Sprintf("%d %d %d", pid, ppid, mem))
	}
	output := ""
	if len(lines) > 0 {
		output = strings.Join(lines, "\n") + "\n"
	}
	return linuxProcessTreeMemory(output, rootPID)
}
