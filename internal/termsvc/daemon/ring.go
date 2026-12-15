// Package daemon holds the per-session core that termd owns: the PTY,
// the emulator screen, and the bounded output ring buffer replayed on
// attach.
//
// The ring is bounded so a session that throws unbounded output cannot grow
// memory without limit (FR7, AC8).
package daemon

import (
	"sync"
)

// DefaultRingSize is the default ring buffer size, 256 KiB (FR7).
const DefaultRingSize = 256 * 1024

// Ring is a fixed-size byte ring buffer. It holds the most recent output
// bytes up to its capacity; writes beyond capacity drop the oldest bytes.
//
// It is safe for concurrent use.
type Ring struct {
	mu    sync.Mutex
	data  []byte
	write int
	count int
	cap   int
}

// NewRing returns a ring buffer with the given capacity in bytes. A zero or
// negative capacity uses DefaultRingSize.
func NewRing(capacity int) *Ring {
	if capacity <= 0 {
		capacity = DefaultRingSize
	}
	return &Ring{
		data: make([]byte, capacity),
		cap:  capacity,
	}
}

// Capacity returns the ring's byte capacity.
func (r *Ring) Capacity() int {
	if r == nil {
		return 0
	}
	return r.cap
}

// Len returns the current number of bytes stored in the ring.
func (r *Ring) Len() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.count
}

// Append copies b into the ring. If the ring is full, the oldest bytes are
// dropped to make room. This is the flood path: it always keeps the ring at
// its limit once full (AC8).
func (r *Ring) Append(b []byte) {
	if r == nil || len(b) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, v := range b {
		r.data[r.write] = v
		r.write = (r.write + 1) % r.cap
		if r.count < r.cap {
			r.count++
		}
	}
}

// Read returns the ring's contents, oldest first, up to its current length.
// The returned slice is a copy; the caller may retain it.
func (r *Ring) Read() []byte {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.count == 0 {
		return nil
	}
	out := make([]byte, r.count)
	idx := 0
	if r.count == r.cap {
		idx = r.write
	}
	for i := 0; i < r.count; i++ {
		pos := (idx + i) % r.cap
		out[i] = r.data[pos]
	}
	return out
}

// Reset clears the ring back to empty.
func (r *Ring) Reset() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.write = 0
	r.count = 0
}
