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
