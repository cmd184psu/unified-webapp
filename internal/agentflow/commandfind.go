// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package agentflow

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/api"
)

// Finding the seat programs, the commands under a program, and which seat a program is.

// seatSessions returns the seat programs running directly in the terminal service on socket.
func seatSessions(table []process, socket string, programs []string) []process {
	service := terminalServicePID(table, socket)
	if service == 0 {
		return nil
	}
	var out []process
	for _, p := range childrenOf(table)[service] {
		if runsProgram(p.command, programs) {
			out = append(out, p)
		}
	}
	return out
}

// shellCommandsUnder returns the outermost shell commands below pid. A shell started inside one is part of it.
func shellCommandsUnder(children map[int][]process, pid int) []process {
	var out []process
	for _, c := range children[pid] {
		switch {
		case strings.Contains(c.command, idleWatchdog):
		case isShellCommand(c.command):
			out = append(out, c)
		default:
			out = append(out, shellCommandsUnder(children, c.pid)...)
		}
	}
	return out
}

func terminalServicePID(table []process, socket string) int {
	for _, p := range table {
		fields := strings.Fields(p.command)
		i := slices.Index(fields, "-socket-path")
		if i >= 0 && i+1 < len(fields) && fields[i+1] == socket {
			return p.pid
		}
	}
	return 0
}

func baseName(path string) string { return filepath.Base(path) }

// runsProgram says the command line runs one of the programs, itself or through an interpreter.
func runsProgram(command string, programs []string) bool {
	fields := strings.Fields(command)
	for _, f := range fields[:min(len(fields), 2)] {
		if slices.Contains(programs, baseName(f)) {
			return true
		}
	}
	return false
}

// isShellCommand says the command line is a shell running a command string.
func isShellCommand(command string) bool {
	fields := strings.Fields(command)
	if len(fields) < 2 {
		return false
	}
	switch baseName(fields[0]) {
	case "bash", "sh", "zsh":
	default:
		return false
	}
	for _, f := range fields[1:] {
		if !strings.HasPrefix(f, "-") {
			return false
		}
		if f == "-c" || f == "-lc" {
			return true
		}
	}
	return false
}

// seatNameOf reads the seat's callsign from the program's environment; "" when it has none.
func seatNameOf(ctx context.Context, pid int) string {
	number := strconv.Itoa(pid)
	if data, err := os.ReadFile("/proc/" + number + "/environ"); err == nil {
		return envValue(strings.Split(string(data), "\x00"), api.SeatNameEnv)
	}
	// macOS has no /proc: ps -E prints the environment after the command.
	out, err := exec.CommandContext(ctx, "ps", "-E", "-ww", "-o", "command=", "-p", number).Output()
	if err != nil {
		return ""
	}
	return envValue(strings.Fields(string(out)), api.SeatNameEnv)
}

func envValue(entries []string, name string) string {
	for _, e := range entries {
		if value, ok := strings.CutPrefix(e, name+"="); ok {
			return value
		}
	}
	return ""
}
