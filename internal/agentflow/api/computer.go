package api

import (
	"net/http"

	"cmd184psu/unified-webapp/internal/agentflow/computer"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// ComputerView is how much of this computer is in use, and the owner's limits on what AF adds to that.
type ComputerView struct {
	InUse  computer.Use    `json:"in_use"`
	Limits []ComputerLimit `json:"limits"`
	// Busy says which limit keeps AF from starting something now, "" when none does.
	Busy string `json:"busy"`
	// BiggestCommand is the watched command that uses the most memory now, nil when there is none.
	BiggestCommand *CommandMemory `json:"biggest_command"`
	// MemoryPerCommandGB is the memory limit for one command a stage starts.
	MemoryPerCommandGB int `json:"memory_per_command_gb"`
}

// CommandMemory is a watched command and how much memory it uses.
type CommandMemory struct {
	Memory  uint64 `json:"memory"`
	Kind    string `json:"kind"`
	Project string `json:"project"`
	Task    string `json:"task"`
	Role    string `json:"role"`
	Command string `json:"command"`
}

// ComputerLimit is one of the sliders.
type ComputerLimit struct {
	store.Tunable
	Value int `json:"value"`
}

func (a *API) getComputer(w http.ResponseWriter, r *http.Request) {
	set, err := a.deps.Store.GetSettings(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	view := ComputerView{InUse: a.deps.Engine.InUse(), Busy: a.deps.Engine.Busy(r.Context())}
	for _, limit := range store.Sliders() {
		if limit.Key == store.TuneMemoryFree && view.InUse.MemoryTotal > 0 {
			limit.Max = int(view.InUse.MemoryTotal >> 30)
		}
		view.Limits = append(view.Limits, ComputerLimit{Tunable: limit, Value: set.Tuned(limit.Key)})
	}
	writeJSON(w, http.StatusOK, view)
}

func (a *API) putComputer(w http.ResponseWriter, r *http.Request) {}
