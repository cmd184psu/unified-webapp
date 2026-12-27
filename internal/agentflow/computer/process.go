package computer

// The readers of process memory. They are apart from the reading itself, so that each is tested everywhere.

// macProcessTreeMemory sums MEMORY_BYTES for rootPID and every descendant in macOS process tree output.
// Input lines are "PID PPID MEMORY_BYTES".
func macProcessTreeMemory(output string, rootPID int) uint64 {
	return 0
}

// linuxProcessTreeMemory sums MEMORY_BYTES for rootPID and every descendant in Linux process tree output.
// Input lines are "PID PPID MEMORY_BYTES".
func linuxProcessTreeMemory(output string, rootPID int) uint64 {
	return 0
}

// macProcessFootprint parses macOS footprint output, including compressed memory.
func macProcessFootprint(text string) uint64 {
	return 0
}

// linuxProcessStatus parses /proc/PID/status text, including VmSwap.
func linuxProcessStatus(text string) uint64 {
	return 0
}
