package api

import (
	"fmt"
	"net/http"

	"cmd184psu/unified-webapp/internal/agentflow/computer"
	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/platform/config"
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
	// MemoryPerCommandError says why that limit could not be read from the config file, "" when it could.
	MemoryPerCommandError string `json:"memory_per_command_error,omitempty"`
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
	view.BiggestCommand = a.biggestTrackedCommand()
	view.MemoryPerCommandGB, view.MemoryPerCommandError = readMemoryPerCommand(a.deps.ConfigPath)
	writeJSON(w, http.StatusOK, view)
}

// biggestTrackedCommand returns the tracked command with the largest process tree memory now.
func (a *API) biggestTrackedCommand() *CommandMemory {
	var biggest *CommandMemory
	var most uint64
	for _, c := range a.deps.Engine.TrackedCommands() {
		if engine.IsAgentProgram(c) {
			continue // the page shows the biggest command, not the biggest worker
		}
		mem := computer.ProcessTreeMemory(c.PID)
		if biggest == nil || mem > most {
			most = mem
			biggest = &CommandMemory{Memory: mem, Kind: c.Kind, Project: c.Project, Task: c.Task, Role: c.Role, Command: c.Command}
		}
	}
	return biggest
}

// memoryPerCommandGB reads the per-command memory limit from the platform config, defaulting to 6.
func (a *API) memoryPerCommandGB() int {
	gb, _ := readMemoryPerCommand(a.deps.ConfigPath)
	return gb
}

// readMemoryPerCommand reads the per-command memory limit, defaulting to 6, and says why the config file could not be read.
func readMemoryPerCommand(path string) (int, string) {
	cfg, err := config.Load(path)
	if err != nil {
		return config.DefaultConfig().Agentflow.MemoryPerCommandGB, err.Error()
	}
	return cfg.Agentflow.MemoryPerCommandGB, ""
}

func (a *API) putComputer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		MemoryPerCommandGB int `json:"memory_per_command_gb"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	gb := body.MemoryPerCommandGB
	if gb < 1 {
		badRequest(w, "memory_per_command_gb", "memory_per_command_gb must be at least 1 GB")
		return
	}
	if totalGB := int(a.deps.Engine.InUse().MemoryTotal >> 30); totalGB > 0 && gb > totalGB {
		badRequest(w, "memory_per_command_gb", fmt.Sprintf("memory_per_command_gb must be at most %d GB, the memory of this computer", totalGB))
		return
	}
	if err := config.SpliceAgentflowMemoryPerCommandGB(a.deps.ConfigPath, gb); err != nil {
		writeErr(w, err)
		return
	}
	a.getComputer(w, r)
}
