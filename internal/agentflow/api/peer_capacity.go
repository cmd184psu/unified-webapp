package api

import (
	"context"
	"math"
	"runtime"
	"strconv"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/peerclient"
)

func parseHostLoad(text string) *float64 {
	fields := strings.Fields(strings.Trim(text, "{} \r\n\t"))
	if len(fields) == 0 {
		return nil
	}
	value, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || value < 0 || math.IsNaN(value) || math.IsInf(value, 0) {
		return nil
	}
	return &value
}

func bytesForBlocks(blocks, size uint64) *uint64 {
	if size == 0 || blocks > math.MaxUint64/size {
		return nil
	}
	n := blocks * size
	return &n
}

func parseLinuxMemory(text string) (available, total *uint64) {
	for line := range strings.SplitSeq(text, "\n") {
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
			available = bytesForBlocks(n, 1024)
		case "MemTotal:":
			total = bytesForBlocks(n, 1024)
		}
	}
	return available, total
}

func parseDarwinMemory(text string) *uint64 {
	header, lines, ok := strings.Cut(text, "\n")
	if !ok {
		return nil
	}
	_, page, ok := strings.Cut(header, "page size of ")
	if !ok {
		return nil
	}
	page, _, _ = strings.Cut(page, " ")
	pageSize, err := strconv.ParseUint(page, 10, 64)
	if err != nil || pageSize == 0 {
		return nil
	}
	values := map[string]uint64{}
	for line := range strings.SplitSeq(lines, "\n") {
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch name {
		case "Pages free", "Pages inactive", "Pages speculative":
			n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(value), "."), 10, 64)
			if err != nil {
				return nil
			}
			values[name] = n
		}
	}
	if len(values) != 3 {
		return nil
	}
	// Purgeable pages may already be in these buckets. Do not add them.
	var pages uint64
	for _, n := range values {
		if n > math.MaxUint64-pages {
			return nil
		}
		pages += n
	}
	return bytesForBlocks(pages, pageSize)
}

// hostinfo supplies a rounded physical memory total when the sysctl is denied.
func parseDarwinMemoryTotal(text string) *uint64 {
	for line := range strings.SplitSeq(text, "\n") {
		value, ok := strings.CutPrefix(line, "Primary memory available:")
		if !ok {
			continue
		}
		fields := strings.Fields(value)
		if len(fields) != 2 {
			return nil
		}
		var unit float64
		switch fields[1] {
		case "gigabytes":
			unit = 1 << 30
		case "megabytes":
			unit = 1 << 20
		default:
			return nil
		}
		n, err := strconv.ParseFloat(fields[0], 64)
		bytes := n * unit
		if err != nil || math.IsNaN(bytes) || bytes < 1 || bytes >= 1<<64 {
			return nil
		}
		total := uint64(bytes)
		return &total
	}
	return nil
}

func (a *API) samplePeerCapacity(ctx context.Context, executing *int) peerclient.HostCapacity {
	probe, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	cores := runtime.NumCPU()
	load := hostLoad(probe)
	memory, memoryTotal, method := hostMemory(probe)
	disk, diskTotal := hostDisk(a.dataDir())
	return peerclient.HostCapacity{
		SampledAt:    time.Now().UnixMilli(),
		Cores:        cores,
		Load1m:       load,
		MemoryFree:   memory,
		MemoryTotal:  memoryTotal,
		MemoryMethod: method,
		DiskFree:     disk,
		DiskTotal:    diskTotal,
		Executing:    executing,
	}
}
