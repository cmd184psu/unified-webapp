package store

import "time"

// Seat is one operator-run seat (a callsign with its backend, profile and
// session). Callsign is the primary key.
type Seat struct {
	Callsign     string    `json:"callsign"`
	Node         string    `json:"node"`
	Provider     string    `json:"provider"`
	Command      []string  `json:"command"`
	Workdir      string    `json:"workdir"`
	Backend      string    `json:"backend"`
	Profile      string    `json:"profile"`
	Session      string    `json:"session"`
	DesiredState string    `json:"desired_state"`
	Created      time.Time `json:"created"`
	Updated      time.Time `json:"updated"`
}

// SeatRest is a seat (backend/model) that is resting: it hit a rate limit or
// stalled, so it takes no new stage until Until. Strike counts the failures in
// a row, and each one lengthens the rest.
type SeatRest struct {
	Backend string `json:"backend"`
	Model   string `json:"model"`
	Until   int64  `json:"until"` // unix ms
	Strike  int    `json:"strike"`
	Since   int64  `json:"since"` // unix ms of the first failure in the streak
	Reason  string `json:"reason"`
}
