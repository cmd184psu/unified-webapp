package api

import (
	"sync"
	"time"
)

// diskUseTTL is how long a disk-use figure is kept. The walks behind it cost over a second on a busy
// machine and every open tab asks every few seconds; a minute-old figure is as good for the UI. 0 turns it off.
var diskUseTTL = time.Minute

// diskUseNow is the clock of the cache (a variable so a test can move it).
var diskUseNow = time.Now

type diskUseEntry struct {
	at    time.Time
	bytes int64
}

var (
	diskUseMu    sync.Mutex
	diskUseCache = map[int64]diskUseEntry{}
)

func resetDiskUseCache() {
	diskUseMu.Lock()
	diskUseCache = map[int64]diskUseEntry{}
	diskUseMu.Unlock()
}

// cachedDiskUse returns the kept figure for key (an effort id; 0 is the total) when it is younger than the
// TTL, and otherwise runs compute and keeps its answer. compute runs without the lock held, so a slow walk
// never blocks other keys.
func cachedDiskUse(key int64, compute func() int64) int64 {
	if diskUseTTL > 0 {
		diskUseMu.Lock()
		if e, ok := diskUseCache[key]; ok && diskUseNow().Sub(e.at) < diskUseTTL {
			diskUseMu.Unlock()
			return e.bytes
		}
		diskUseMu.Unlock()
	}
	v := compute()
	if diskUseTTL > 0 {
		diskUseMu.Lock()
		diskUseCache[key] = diskUseEntry{at: diskUseNow(), bytes: v}
		diskUseMu.Unlock()
	}
	return v
}
