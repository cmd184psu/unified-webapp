// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package agentflow

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The commands a worker's program runs are found in the process list, so this does not depend on which shell the
// program starts them with. The programs are the managed seats in the terminal service and the agents AF started.

// commandWatchEvery is how often the process list is read for new commands.
const commandWatchEvery = time.Second

// idleWatchdog marks a helper a seat program keeps running; it is not a command of the model's.
const idleWatchdog = "terminal-reset-watchdog"

// commandKind is the kind a command found under a program is tracked under.
const (
	seatCommandKind  = "seat"
	agentCommandKind = "shell"
)

// detachedParent is the parent a program gets when it breaks away from what started it.
const detachedParent = 1

// process is one line of the process list.
type process struct {
	pid, ppid int
	command   string
}

// commandTracker is the part of the engine that watches commands for memory use.
type commandTracker interface {
	TrackCommand(runner.TrackedCommand)
	UntrackCommand(pid int)
	TrackedCommands() []runner.TrackedCommand
	SeatWork(ctx context.Context, callsign string) (runner.TrackedCommand, bool)
}

// found is a command the watch found running, with what the engine is to be told about it.
type found struct {
	process process
	labels  runner.TrackedCommand
	// seat is the callsign to tell when the command is stopped; "" tells nobody.
	seat string
}

// commandWatch keeps the engine told about the commands running under seats and agents.
type commandWatch struct {
	engine commandTracker
	store  *store.Store
	// tracked are the commands this watch told the engine about.
	tracked map[int]bool
	// started remembers every program seen under a command, so one that breaks away is still watched.
	started map[int]found
	// seatNames caches the callsign of each seat program.
	seatNames map[int]string
}

func newCommandWatch(e commandTracker, st *store.Store) *commandWatch {
	return &commandWatch{engine: e, store: st, tracked: map[int]bool{}, started: map[int]found{}, seatNames: map[int]string{}}
}

// run watches until ctx ends.
func (w *commandWatch) run(ctx context.Context, done chan<- struct{}) {
	defer close(done)
	ticker := time.NewTicker(commandWatchEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.look(ctx)
		}
	}
}

// look reads the process list once and brings the engine up to date.
func (w *commandWatch) look(ctx context.Context) {
	table, err := processTable(ctx)
	if err != nil {
		return
	}
	running := append(w.underSeats(ctx, table), w.underAgents(table)...)
	w.remember(table, running)
	running = append(running, w.brokenAway(table)...)
	w.update(running)
}

// underSeats finds the commands running under the managed seats, labelled with what each seat is working on.
func (w *commandWatch) underSeats(ctx context.Context, table []process) []found {
	socket, programs, ok := w.seats(ctx)
	if !ok {
		return nil
	}
	children := childrenOf(table)
	var out []found
	for _, session := range seatSessions(table, socket, programs) {
		commands := shellCommandsUnder(children, session.pid)
		if len(commands) == 0 {
			continue
		}
		callsign := w.seatName(ctx, session.pid)
		labels := w.seatLabels(ctx, callsign)
		for _, c := range commands {
			out = append(out, found{process: c, labels: labelled(labels, seatCommandKind, c), seat: callsign})
		}
	}
	return out
}

func (w *commandWatch) seatLabels(ctx context.Context, callsign string) runner.TrackedCommand {
	if callsign == "" {
		return runner.TrackedCommand{}
	}
	record, err := w.store.GetSeat(ctx, callsign)
	if err != nil {
		return runner.TrackedCommand{}
	}
	labels, _ := w.engine.SeatWork(ctx, record.Backend)
	return labels
}

func (w *commandWatch) seatName(ctx context.Context, pid int) string {
	name, ok := w.seatNames[pid]
	if !ok {
		name = seatNameOf(ctx, pid)
		w.seatNames[pid] = name
	}
	return name
}

// underAgents finds the shell commands the agent programs are running.
func (w *commandWatch) underAgents(table []process) []found {
	children := childrenOf(table)
	var out []found
	for _, agent := range w.engine.TrackedCommands() {
		if !engine.IsAgentProgram(agent) {
			continue
		}
		for _, c := range shellCommandsUnder(children, agent.PID) {
			out = append(out, found{process: c, labels: labelled(agent, agentCommandKind, c)})
		}
	}
	return out
}

// labelled is what the engine is told about command p, which belongs to the work named by from.
func labelled(from runner.TrackedCommand, kind string, p process) runner.TrackedCommand {
	return runner.TrackedCommand{PID: p.pid, Kind: kind, Project: from.Project, Build: from.Build, Task: from.Task,
		Role: from.Role, Command: p.command}
}

// remember notes every program running under a command, the ones AF tracks itself (checks, direct shells) included.
func (w *commandWatch) remember(table []process, running []found) {
	byPID := map[int]process{}
	for _, p := range table {
		byPID[p.pid] = p
	}
	all := slices.Clone(running)
	for _, c := range w.engine.TrackedCommands() {
		if !engine.IsAgentProgram(c) && !w.tracked[c.PID] {
			if p, ok := byPID[c.PID]; ok && c.PID > detachedParent {
				all = append(all, found{process: p, labels: c})
			}
		}
	}
	for _, f := range all {
		for _, pid := range treeOf(table, f.process.pid) {
			if p, ok := byPID[pid]; ok && !strings.Contains(p.command, idleWatchdog) {
				w.started[pid] = found{process: p, labels: labelled(f.labels, f.labels.Kind, p)}
			}
		}
	}
}

// brokenAway returns the remembered programs that left their command and still run, and forgets the ended ones.
func (w *commandWatch) brokenAway(table []process) []found {
	alive := map[int]process{}
	for _, p := range table {
		alive[p.pid] = p
	}
	var out []found
	for pid, f := range w.started {
		p, ok := alive[pid]
		switch {
		case !ok || p.command != f.process.command:
			delete(w.started, pid) // ended, or the number now belongs to another program
		case p.ppid == detachedParent && pid != os.Getpid():
			out = append(out, found{process: p, labels: f.labels})
		}
	}
	return out
}

// update tracks the commands that are new and drops the ones that ended.
func (w *commandWatch) update(running []found) {
	now := map[int]bool{}
	for _, f := range running {
		now[f.process.pid] = true
		if !w.tracked[f.process.pid] {
			w.track(f)
		}
	}
	for pid := range w.tracked {
		if !now[pid] {
			w.engine.UntrackCommand(pid)
		}
	}
	w.tracked = now
}

func (w *commandWatch) track(f found) {
	stop := commandStop{pid: f.process.pid, seat: f.seat, store: w.store}
	c := f.labels
	c.Started, c.Cancel = time.Now(), stop.cancel
	w.engine.TrackCommand(c)
}

// seats returns the terminal service's socket and the names of the programs the managed seats run.
func (w *commandWatch) seats(ctx context.Context) (string, []string, bool) {
	if w.store == nil {
		return "", nil, false
	}
	set, err := w.store.GetSettings(ctx)
	if err != nil {
		return "", nil, false
	}
	socket, ok := strings.CutPrefix(set.SeatMux, mux.TermsvcPrefix)
	if !ok {
		return "", nil, false
	}
	seats, err := w.store.ListSeats(ctx)
	if err != nil {
		return "", nil, false
	}
	var programs []string
	for _, s := range seats {
		if len(s.Command) > 0 {
			programs = append(programs, baseName(s.Command[0]))
		}
	}
	return socket, programs, len(programs) > 0
}

// processTable reads every process with its parent and full command line.
func processTable(ctx context.Context) ([]process, error) {
	out, err := exec.CommandContext(ctx, "ps", "-axww", "-o", "pid=,ppid=,command=").Output()
	if err != nil {
		return nil, err
	}
	return parseProcessTable(string(out)), nil
}

func parseProcessTable(out string) []process {
	var table []process
	for line := range strings.SplitSeq(out, "\n") {
		first, rest, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		second, command, ok := strings.Cut(strings.TrimSpace(rest), " ")
		if !ok {
			continue
		}
		pid, err1 := strconv.Atoi(first)
		ppid, err2 := strconv.Atoi(second)
		if err1 != nil || err2 != nil {
			continue
		}
		table = append(table, process{pid: pid, ppid: ppid, command: strings.TrimSpace(command)})
	}
	return table
}

// killTree ends root and everything it started, programs that left its process group included.
func killTree(table []process, root int) {
	if root <= detachedParent || root == os.Getpid() {
		return
	}
	pids := treeOf(table, root)
	// Children first, so none is handed to another parent before it is ended.
	slices.Reverse(pids)
	for _, pid := range pids {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

// treeOf lists root and all its descendants, parents before children.
func treeOf(table []process, root int) []int {
	children := childrenOf(table)
	out := []int{root}
	for i := 0; i < len(out); i++ {
		for _, c := range children[out[i]] {
			out = append(out, c.pid)
		}
	}
	return out
}

func childrenOf(table []process) map[int][]process {
	children := map[int][]process{}
	for _, p := range table {
		children[p.ppid] = append(children[p.ppid], p)
	}
	return children
}
