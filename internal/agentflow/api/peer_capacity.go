package api

import (
	"context"
	"math"
	"runtime"
	"strconv"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/computer"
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

func (a *API) samplePeerCapacity(ctx context.Context, executing *int) peerclient.HostCapacity {
	probe, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	cores := runtime.NumCPU()
	load := hostLoad(probe)
	use := a.deps.Engine.InUse()
	disk, diskTotal := hostDisk(a.dataDir())
	out := peerclient.HostCapacity{
		SampledAt:  time.Now().UnixMilli(),
		Cores:      cores,
		Load1m:     load,
		Processors: measured(use.Processors),
		DiskBusy:   measured(use.Disk),
		DiskFree:   disk,
		DiskTotal:  diskTotal,
		Executing:  executing,
	}
	if use.MemoryTotal > 0 {
		out.MemoryFree, out.MemoryTotal = &use.MemoryFree, &use.MemoryTotal
	}
	return out
}

// measured is a share as it goes to other nodes: nil when it is not known.
func measured(share float64) *float64 {
	if share == computer.Unknown {
		return nil
	}
	return &share
}
