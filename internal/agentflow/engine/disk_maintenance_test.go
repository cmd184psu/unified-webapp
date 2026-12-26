// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestDiskPressureReplay(t *testing.T) {
	h := newStageHomeHarness(t)
	ctx := context.Background()
	f := h.dispProject("diskreplay", "any", indep(3))
	var markers []string
	for i, task := range f.tasks {
		id := stageHomeFixture(t, h, task.ID, model.StageDone, OutcomePass, model.OutcomePassed, int64(2000-i))
		markers = append(markers, seedStageHome(t, h, id))
	}
	calls := 0
	samples := []int64{31 * giB, 30 * giB, 25 * giB, 31 * giB}
	h.eng.deps.StageHomeFreeSpace = func() (int64, error) {
		value := samples[calls]
		calls++
		return value, nil
	}
	h.eng.maintainStageHomePressure(ctx)
	if calls != 1 {
		t.Fatalf("above threshold took %d samples", calls)
	}
	for _, marker := range markers {
		if _, err := os.Stat(marker); err != nil {
			t.Fatal(err)
		}
	}
	h.eng.maintainStageHomePressure(ctx)
	if calls != len(samples) {
		t.Fatalf("sampled %d times, want %d", calls, len(samples))
	}
	if _, err := os.Stat(markers[0]); err != nil {
		t.Fatal("newest home should survive recovery", err)
	}
	for _, marker := range markers[1:] {
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatal("old home should be reclaimed", err)
		}
	}
	events, err := h.st.ListEvents(ctx, "service", "disk", 8)
	if err != nil || len(events) != 1 || events[0].DetailJSON !=
		`{"free_after":33285996544,"free_before":32212254720,"homes_removed":2,"problem":""}` {
		t.Fatalf("pressure batch = %+v, %v", events, err)
	}

	var free int64
	h.eng.deps.StageHomeFreeSpace = func() (int64, error) { return free, nil }
	for _, tc := range []struct {
		free            int64
		warning, paused bool
	}{
		{25*giB + 1, false, false}, {25 * giB, true, false},
		{20*giB + 1, true, false}, {20 * giB, true, true},
		{19 * giB, true, true}, {14 * giB, true, true}, {31 * giB, false, false},
	} {
		free = tc.free
		h.eng.maintainStageHomePressure(ctx)
		items := h.eng.diskLowAttention()
		if (len(items) == 1) != tc.warning || h.eng.DiskLow(ctx) != tc.paused {
			t.Fatalf("free %d: attention=%v paused=%v", free, items, h.eng.DiskLow(ctx))
		}
		if tc.warning && !strings.Contains(items[0].Message, "GB are free") {
			t.Fatalf("missing measured free space in %q", items[0].Message)
		}
	}
}

func TestDiskPressureAdmissionAndDisabledLegacyFloor(t *testing.T) {
	h := newStageHomeHarness(t)
	ctx := context.Background()
	f := h.dispProject("diskadmission", "any", indep(1))
	var free int64 = 20 * giB
	h.eng.deps.StageHomeFreeSpace = func() (int64, error) { return free, nil }
	spec := store.StageSpec{Effort: f.effort, Role: "verify", Backend: verifyBackend}
	payload := StagePayload{Project: f.slug, Effort: f.effort}
	if _, _, err := h.eng.Submit(ctx, VerifyLane, spec, payload); !errors.Is(err, errDiskPressureAdmission) {
		t.Fatalf("shared submit at the owner's line: %v", err)
	}
	stages, err := h.st.ListEffortStages(ctx, f.effort)
	if err != nil || len(stages) != 0 {
		t.Fatalf("paused admission created stages: %v, %v", stages, err)
	}
	free++
	if _, _, err := h.eng.Submit(ctx, VerifyLane, spec, payload); err != nil {
		t.Fatal(err)
	}
	settings, err := h.st.GetSettings(ctx)
	if err != nil || !settings.StageHomePressureEnabled {
		t.Fatalf("legacy database pressure default: %v, %v", settings.StageHomePressureEnabled, err)
	}
	if err := h.st.UpdateSettings(ctx, "test", map[string]string{"stage_home_pressure_enabled": "off"}); err != nil {
		t.Fatal(err)
	}
	id := stageHomeFixture(t, h, f.tasks[0].ID, model.StageDone, OutcomePass, model.OutcomePassed, 1000)
	protected := seedStageHome(t, h, id)
	free = 20 * giB
	h.eng.maintainStageHomePressure(ctx)
	if h.eng.DiskLow(ctx) {
		t.Fatal("disabled pressure paused at the strict legacy boundary")
	}
	free--
	if !h.eng.DiskLow(ctx) {
		t.Fatal("disabled pressure lost the legacy dispatcher floor")
	}
	if _, _, err := h.eng.Submit(ctx, VerifyLane, spec, payload); err != nil {
		t.Fatalf("disabled pressure changed other admission paths: %v", err)
	}
	if _, err := os.Stat(protected); err != nil {
		t.Fatal("disabled pressure reclaimed a home", err)
	}
}

func TestDiskPressureCachedAttention(t *testing.T) {
	h := newStageHomeHarness(t)
	ctx := context.Background()
	now := time.Unix(6000, 0)
	h.eng.deps.Clock = func() time.Time { return now }
	probes := 0
	h.eng.deps.StageHomeFreeSpace = func() (int64, error) { probes++; return 25 * giB, nil }
	h.eng.maintainStageHomePressure(ctx)
	first := h.eng.diskLowAttention()
	now = now.Add(time.Minute)
	h.eng.maintainStageHomePressure(ctx)
	second := h.eng.diskLowAttention()
	if len(first) != 1 || len(second) != 1 || first[0].Since != second[0].Since || probes != 2 {
		t.Fatalf("attention re-probed or changed identity: %v %v, %d samples", first, second, probes)
	}
	h.eng.deps.StageHomeFreeSpace = func() (int64, error) { return 0, errors.New("fixture probe failure") }
	h.eng.maintainStageHomePressure(ctx)
	got := h.eng.diskLowAttention()
	if len(got) != 1 || !strings.Contains(got[0].Message, "fixture probe failure") || strings.Contains(got[0].Message, "0.0 GB") {
		t.Fatalf("bad failed-sample attention: %v", got)
	}
}

func TestDiskPressureContinuesPastMissingHomes(t *testing.T) {
	h := newStageHomeHarness(t)
	ctx := context.Background()
	f := h.dispProject("diskmissinghomes", "any", indep(stageHomeBatchSize+1))
	var marker string
	for i, task := range f.tasks {
		id := stageHomeFixture(t, h, task.ID, model.StageDone, OutcomePass, model.OutcomePassed, int64(1000+i))
		if i == stageHomeBatchSize {
			marker = seedStageHome(t, h, id)
		}
	}
	h.eng.deps.StageHomeFreeSpace = func() (int64, error) { return 30 * giB, nil }
	h.eng.maintainStageHomePressure(ctx)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("first batch's missing homes blocked a real candidate: %v", err)
	}
	if h.eng.diskPressure.lastBatch != 1 {
		t.Fatalf("reclamation credit = %d, want 1", h.eng.diskPressure.lastBatch)
	}
}

// A full disk is announced in debug mode too, and private homes make room as usual.
func TestDebugModeStillAnnouncesAFullDisk(t *testing.T) {
	h := newStageHomeHarness(t)
	ctx := context.Background()
	f := h.dispProject("diskdebug", "any", indep(1))
	id := stageHomeFixture(t, h, f.tasks[0].ID, model.StageDone, OutcomePass, model.OutcomePassed, time.Now().UnixMilli())
	kept := seedStageHome(t, h, id)
	if err := h.st.UpdateSettings(ctx, "t", map[string]string{"debug_mode": "on"}); err != nil {
		t.Fatal(err)
	}
	h.eng.deps.StageHomeFreeSpace = func() (int64, error) { return 19 * giB, nil }
	h.eng.maintainStageHomePressure(ctx)
	if items := h.eng.diskLowAttention(); len(items) != 1 || !strings.Contains(items[0].Message, "starts nothing new") {
		t.Errorf("attention = %+v", items)
	}
	if _, err := os.Stat(kept); !os.IsNotExist(err) {
		t.Errorf("a private home was not used to make room: %v", err)
	}
}
