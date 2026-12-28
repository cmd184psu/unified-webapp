// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import "testing"

// fakeSizes gives each made-up program a made-up size.
type fakeSizes map[int]uint64

func (s fakeSizes) of(pid int) uint64 { return s[pid] }

func TestTheBiggestCommandIsEndedBeforeAnyAgent(t *testing.T) {
	sizes := fakeSizes{1: 900, 2: 10, 3: 20}
	cs := []TrackedCommand{{PID: 1, Kind: agentRunnerKind}, {PID: 2, Kind: "shell"}, {PID: 3, Kind: "check"}}
	if got, used, ok := biggestCommand(cs, sizes.of); !ok || got.PID != 3 || used != 20 {
		t.Fatalf("biggest = %+v (%d), want command 3", got, used)
	}
}

func TestTheBiggestAgentIsEndedWhenNoCommandRuns(t *testing.T) {
	sizes := fakeSizes{1: 10, 2: 900}
	cs := []TrackedCommand{{PID: 1, Kind: agentRunnerKind}, {PID: 2, Kind: agentModelKind}}
	if got, _, ok := biggestCommand(cs, sizes.of); !ok || got.PID != 2 {
		t.Fatalf("biggest = %+v, want agent 2", got)
	}
}

func TestNothingIsEndedWhenNothingRuns(t *testing.T) {
	if _, _, ok := biggestCommand(nil, fakeSizes{}.of); ok {
		t.Fatal("a command was chosen from none")
	}
}
