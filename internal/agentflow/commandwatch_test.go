// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package agentflow

import (
	"context"
	"os"
	"os/exec"
	"reflect"
	"syscall"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/api"
	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/runner/agy"
	"cmd184psu/unified-webapp/internal/agentflow/runner/claude"
	"cmd184psu/unified-webapp/internal/agentflow/runner/codex"
	"cmd184psu/unified-webapp/internal/agentflow/runner/grok"
	"cmd184psu/unified-webapp/internal/agentflow/runner/muse"
	"cmd184psu/unified-webapp/internal/agentflow/runner/opencode"
)

// The process list of a terminal service with one seat running a command and one idle, and an owner's own shell.
const seatProcesses = `
  1     0 /sbin/launchd
  864   1 /opt/bin/termd -socket-path /data/termd.sock -homes-root /data/homes
  10  864 node /opt/homebrew/bin/freebuff
  11   10 /data/homes/home-1/.config/manicode/freebuff
  12   11 /bin/sh -c cat >/dev/null 2>&1 terminal-reset-watchdog
  16   11 /data/homes/home-1/.config/manicode/freebuff --terminal-command-broker
  13   16 bash -c go test ./... && echo done
  14   13 /bin/sh -c inner shell
  15   14 go test ./...
  20  864 node /opt/homebrew/bin/freebuff
  21   20 /data/homes/home-2/.config/manicode/freebuff
  30  864 /bin/zsh -l
  31   30 bash -c the owner's own command
  40    1 bash -c nothing to do with a seat
`

func commandsUnderSeats(table []process, socket string) []process {
	var out []process
	for _, s := range seatSessions(table, socket, []string{"freebuff"}) {
		out = append(out, shellCommandsUnder(childrenOf(table), s.pid)...)
	}
	return out
}

func TestSeatCommandsAreTheOutermostShellsUnderSeatPrograms(t *testing.T) {
	table := parseProcessTable(seatProcesses)
	want := []process{{pid: 13, ppid: 16, command: "bash -c go test ./... && echo done"}}
	if got := commandsUnderSeats(table, "/data/termd.sock"); !reflect.DeepEqual(got, want) {
		t.Fatalf("seat commands = %+v, want %+v", got, want)
	}
	if other := commandsUnderSeats(table, "/data/other.sock"); other != nil {
		t.Fatalf("another terminal service: %+v, want none", other)
	}
}

func TestShellCommandsAreTrackedUnderAnAgent(t *testing.T) {
	eng := &engine.Engine{}
	eng.TrackCommand(runner.TrackedCommand{PID: 500, Kind: "runner", Project: "p", Task: "T5", Role: "worker"})
	w := newCommandWatch(eng, nil)
	got := w.underAgents(parseProcessTable("500 1 claude\n501 500 /bin/zsh -c -l make\n502 501 make\n"))
	if len(got) != 1 || got[0].process.pid != 501 {
		t.Fatalf("under the agent = %+v, want the one shell command", got)
	}
	if l := got[0].labels; l.Project != "p" || l.Task != "T5" || l.Role != "worker" || l.Kind != agentCommandKind {
		t.Fatalf("labels = %+v, want the agent's work", l)
	}
}

func TestAProgramThatBreaksAwayIsStillTracked(t *testing.T) {
	eng := &engine.Engine{}
	eng.TrackCommand(runner.TrackedCommand{PID: 600, Kind: "check", Project: "p", Task: "T1", Command: "npm test"})
	w := newCommandWatch(eng, nil)
	w.remember(parseProcessTable("600 1 npm test\n601 600 browser daemon\n"), nil)
	eng.UntrackCommand(600)
	away := w.brokenAway(parseProcessTable("601 1 browser daemon\n"))
	if len(away) != 1 || away[0].process.pid != 601 || away[0].labels.Task != "T1" {
		t.Fatalf("broken away = %+v, want the daemon under its task", away)
	}
	if again := w.brokenAway(parseProcessTable("601 1 another program with that number\n")); len(again) != 0 {
		t.Fatalf("a reused number is tracked: %+v", again)
	}
}

func TestCommandWatchTracksAndUntracks(t *testing.T) {
	eng := &engine.Engine{}
	w := newCommandWatch(eng, nil)
	w.update([]found{{process: process{pid: 900001}, labels: runner.TrackedCommand{PID: 900001, Kind: "seat"}}})
	got := eng.TrackedCommands()
	if len(got) != 1 || got[0].PID != 900001 || got[0].Cancel == nil {
		t.Fatalf("tracked = %+v, want the one command with its own cancel", got)
	}
	w.update(nil)
	if left := eng.TrackedCommands(); len(left) != 0 {
		t.Fatalf("tracked after the command ended = %+v, want none", left)
	}
}

// Stopping a command ends everything it started.
func TestStoppingACommandEndsItsTree(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "sleep 60 & wait")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go waitInto(cmd, ended)
	var tree []int
	for deadline := time.Now().Add(5 * time.Second); len(tree) < 2 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		table, err := processTable(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		tree = treeOf(table, cmd.Process.Pid)
	}
	if len(tree) < 2 {
		t.Fatalf("tree = %v, want the shell and its sleep", tree)
	}
	commandStop{pid: cmd.Process.Pid}.cancel(engine.MemoryStopped{Amount: 2, Limit: 1})
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the command is still running")
	}
	for deadline := time.Now().Add(5 * time.Second); syscall.Kill(tree[1], 0) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("program %d started by the command is still running", tree[1])
		}
	}
}

func waitInto(cmd *exec.Cmd, ended chan<- error) { ended <- cmd.Wait() }

// The callsign is read back from a running program. This test's own program stands in for the seat, because macOS
// hides the environment of its own system programs.
func TestSeatNameIsReadFromTheProgram(t *testing.T) {
	if os.Getenv("AF_SEAT_NAME_HELPER") != "" {
		time.Sleep(30 * time.Second)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestSeatNameIsReadFromTheProgram$")
	cmd.Env = []string{"AF_SEAT_NAME_HELPER=1", api.SeatNameEnv + "=fb-9z"}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	name := ""
	for deadline := time.Now().Add(5 * time.Second); name == "" && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		name = seatNameOf(context.Background(), cmd.Process.Pid)
	}
	if name != "fb-9z" {
		t.Fatalf("seat name = %q, want fb-9z", name)
	}
}

// Every runner that starts a program must be given the engine, or its commands are never watched.
func TestEveryRunnerIsGivenTheEngine(t *testing.T) {
	eng := &engine.Engine{}
	m, ok := newRunner(nil, nil, &seats{}, nil, eng).(*runner.Mux)
	if !ok {
		t.Fatal("the runner is not a mux")
	}
	given := map[string]bool{
		"opencode":     m.Default.(*opencode.Adapter).Engine == eng,
		grok.APIType:   m.ByType[grok.APIType].(*grok.Adapter).Engine == eng,
		codex.APIType:  m.ByType[codex.APIType].(*codex.Adapter).Engine == eng,
		claude.APIType: m.ByType[claude.APIType].(*claude.Adapter).Engine == eng,
		muse.APIType:   m.ByType[muse.APIType].(*muse.Adapter).Engine == eng,
		agy.APIType:    m.ByType[agy.APIType].(*agy.Adapter).Engine == eng,
	}
	for name, ok := range given {
		if !ok {
			t.Errorf("the %s runner was not given the engine", name)
		}
	}
}

// A command that ended between two looks must not stand for any other program.
func TestAnEndedCommandRemembersNothing(t *testing.T) {
	eng := &engine.Engine{}
	eng.TrackCommand(runner.TrackedCommand{PID: 700, Kind: "check", Project: "p", Task: "T1"})
	w := newCommandWatch(eng, nil)
	w.remember(parseProcessTable("1 0 /sbin/launchd\n50 1 another program\n51 50 its child\n"), nil)
	if len(w.started) != 0 {
		t.Fatalf("remembered %+v, want nothing", w.started)
	}
	if away := w.brokenAway(parseProcessTable("50 1 another program\n")); len(away) != 0 {
		t.Fatalf("broken away = %+v, want nothing", away)
	}
}
