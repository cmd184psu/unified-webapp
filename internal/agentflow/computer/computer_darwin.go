package computer

import (
	"context"
	"os/exec"
	"time"

	"golang.org/x/sys/unix"
)

// measure reads the disks' counters, and lets iostat watch the processors for a second: this system has no counter
// for them that a program can read.
func measure(ctx context.Context, _ counted) (now counted, processors float64) {
	now.at, processors = time.Now(), Unknown
	if text, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", "-c", "IOBlockStorageDriver", "-r", "-w0").Output(); err == nil {
		now.diskBusy = macDiskBusy(string(text))
	}
	if text, err := exec.CommandContext(ctx, "/usr/sbin/iostat", "-n", "0", "-w", "1", "-c", "2").Output(); err == nil {
		processors = macProcessors(string(text))
	}
	return now, processors
}

// Memory is how much memory is free or can be freed at once, and how much there is.
func Memory(ctx context.Context) (free, total uint64) {
	total, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return 0, 0
	}
	text, err := exec.CommandContext(ctx, "/usr/bin/vm_stat").Output()
	if err != nil {
		return 0, 0
	}
	used, ok := macMemoryUsed(string(text))
	if !ok {
		return 0, 0
	}
	return total - min(total, used), total
}
