// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

func TestDiskPressureScheduledTick(t *testing.T) {
	h := newHarness(t)
	h.widthZ = true
	var free atomic.Int64
	free.Store(31 * giB)
	ticks := make(chan time.Time, 1)
	now := time.Unix(6000, 0)
	h.tweak = func(d *Deps) {
		d.Tick = ticks
		d.Clock = func() time.Time { return now }
		d.StageHomeFreeSpace = func() (int64, error) { return free.Load(), nil }
	}
	h.start()
	h.startEngine()
	f := h.dispProject("disktick", "any", indep(2))
	closed := stageHomeFixture(t, h, f.tasks[0].ID, model.StageDone, OutcomePass, model.OutcomePassed, 1000)
	open := stageHomeFixture(t, h, f.tasks[1].ID, model.StageDone, OutcomePass, "", 1100)
	marker := seedStageHome(t, h, closed)
	protected := seedStageHome(t, h, open)
	free.Store(30 * giB)
	ticks <- now
	waitUntil(t, "scheduled retirement at the line where AF makes room", func() bool {
		ctx := context.Background()
		events, err := h.st.ListEvents(ctx, "service", "disk", 8)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range events {
			if ev.Action != "disk.pressure_batch" {
				continue
			}
			_, err = os.Stat(marker)
			return os.IsNotExist(err)
		}
		return false
	})
	if _, err := os.Stat(protected); err != nil {
		t.Fatal(err)
	}
}
