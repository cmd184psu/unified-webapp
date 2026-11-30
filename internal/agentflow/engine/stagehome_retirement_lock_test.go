//go:build darwin || linux

// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"golang.org/x/sys/unix"
)

func TestStageHomeRetirementRespectsProcessLock(t *testing.T) {
	h := newStageHomeHarness(t)
	f := h.dispProject("retirementlock", "any", indep(1))
	id := stageHomeFixture(t, h, f.tasks[0].ID, model.StageDone, OutcomePass, model.OutcomePassed, 1000)
	marker := seedStageHome(t, h, id)
	lock, err := os.OpenFile(filepath.Join(h.eng.deps.DataDir, ".stage-home-retirement.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	n, err := h.eng.PruneStageHomesNow(context.Background())
	if err != nil || n != 0 {
		t.Fatalf("competing prune removed %d homes while the other operation held the lock: %v", n, err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal(err)
	}
}
