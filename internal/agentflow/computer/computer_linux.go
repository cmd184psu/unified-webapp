package computer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func measure(_ context.Context, before counted) (now counted, processors float64) {
	stat, _ := os.ReadFile("/proc/stat")
	now.at = time.Now()
	now.busy, now.all = linuxProcessors(string(stat))
	disks, _ := filepath.Glob("/sys/block/*/stat")
	for _, path := range disks {
		if madeUpDisk(filepath.Base(filepath.Dir(path))) {
			continue
		}
		if data, err := os.ReadFile(path); err == nil {
			now.diskBusy += linuxDiskBusy(string(data))
		}
	}
	return now, processorShare(before, now)
}

// madeUpDisk says whether a disk is only a view of another one or of memory.
func madeUpDisk(name string) bool {
	for _, start := range []string{"loop", "ram", "zram", "dm-", "md"} {
		if strings.HasPrefix(name, start) {
			return true
		}
	}
	return false
}

// Memory is how much memory is free or can be freed at once, and how much there is.
func Memory(context.Context) (free, total uint64) {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	return linuxMemory(string(data))
}
