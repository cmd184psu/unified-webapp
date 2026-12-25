package engine

import (
	"maps"
	"sync"
)

// lentSeats are the seats of this node that write for another one now, each with its work.
type lentSeats struct {
	mu   sync.Mutex
	jobs map[string]SeatJob
}

// take notes that a seat works for another node. It is false when the seat already does.
func (l *lentSeats) take(seat string, job SeatJob) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, taken := l.jobs[seat]; taken {
		return false
	}
	if l.jobs == nil {
		l.jobs = map[string]SeatJob{}
	}
	l.jobs[seat] = job
	return true
}

func (l *lentSeats) give(seat string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.jobs, seat)
}

// beat notes that the seat's work moves on.
func (l *lentSeats) beat(seat string, now int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if job, ok := l.jobs[seat]; ok {
		job.LastOutput = now
		l.jobs[seat] = job
	}
}

func (l *lentSeats) all() map[string]SeatJob {
	l.mu.Lock()
	defer l.mu.Unlock()
	return maps.Clone(l.jobs)
}
