//go:build darwin || linux

// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func TestStageHomeRetirementCompetingStores(t *testing.T) {
	h := newStageHomeHarness(t)
	ctx := context.Background()
	f := h.dispProject("competingpruners", "any", indep(2))
	stage := stageHomeFixture(t, h, f.tasks[0].ID, model.StageDone, OutcomePass, model.OutcomePassed, 1000)
	protected := stageHomeFixture(t, h, f.tasks[1].ID, model.StageDone, OutcomePass, model.OutcomeFailed, 1100)
	marker, kept := seedStageHome(t, h, stage), seedStageHome(t, h, protected)
	other, err := store.Open(h.afPath)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	e := &Engine{deps: Deps{Store: other, DataDir: h.eng.deps.DataDir, Clock: time.Now,
		StageHomeFreeSpace: h.eng.deps.StageHomeFreeSpace}}
	start := make(chan struct{})
	results := make(chan int, 2)
	failures := make(chan error, 2)
	for _, eng := range []*Engine{h.eng, e} {
		go func() {
			<-start
			n, err := eng.PruneStageHomesNow(ctx)
			results <- n
			failures <- err
		}()
	}
	close(start)
	if n := <-results + <-results; n != 1 {
		t.Errorf("competing prunes reported %d total removals", n)
	}
	for range 2 {
		if err := <-failures; err != nil {
			t.Error(err)
		}
	}
	assertStageHomeRetirement(t, h.st, stage, true)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Error("original home survived", err)
	}
	for _, name := range []string{kept, filepath.Join(h.eng.StageDir(stage), "prompt.md"), filepath.Join(h.eng.StageDir(stage), "events.jsonl")} {
		if _, err := os.Stat(name); err != nil {
			t.Error(err)
		}
	}
}

func TestStageHomeRetirementRecoversAfterProcessExit(t *testing.T) {
	for _, point := range []string{"claimed", "renamed", "detached", "removed", "replaced"} {
		t.Run(point, func(t *testing.T) {
			h := newStageHomeHarness(t)
			ctx := context.Background()
			f := h.dispProject("interruption", "any", indep(2))
			stage := stageHomeFixture(t, h, f.tasks[0].ID, model.StageDone, OutcomePass, model.OutcomePassed, 1000)
			protected := stageHomeFixture(t, h, f.tasks[1].ID, model.StageDone, OutcomePass, model.OutcomeFailed, 1100)
			original, kept := seedStageHome(t, h, stage), seedStageHome(t, h, protected)
			root := h.eng.deps.DataDir
			if err := os.WriteFile(filepath.Join(root, "retirement-test-fixture"), []byte("synthetic"), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestStageHomeRetirementCrashHelper$", "--",
				h.afPath, root, strconv.FormatInt(stage, 10), point)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 87 {
				t.Fatalf("synthetic process failed to reach %s: %v %s", point, err, out)
			}
			claim, err := h.st.StageHomeClaim(ctx)
			if err != nil || claim.ID != stage || claim.Event == 0 {
				t.Fatalf("durable claim after exit = %+v, %v", claim, err)
			}
			wantDetached := point == "detached" || point == "removed"
			if claim.Detached != wantDetached {
				t.Fatalf("durable phase = detached %v, want %v", claim.Detached, wantDetached)
			}
			replacement := filepath.Join(h.eng.StageHomeDir(stage), "new-owner")
			if point == "replaced" {
				if err := os.Rename(h.eng.StageHomeDir(stage), filepath.Join(h.eng.StageDir(stage), "unrelated")); err != nil {
					t.Fatal(err)
				}
			}
			if point != "claimed" {
				if err := os.Mkdir(h.eng.StageHomeDir(stage), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(replacement, []byte("new data"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			quarantine := filepath.Join(h.eng.StageDir(stage), stageHomeQuarantine(claim))
			h.tweak = func(d *Deps) {
				d.DataDir = root
				d.StageHomeFreeSpace = func() (int64, error) { return 35*giB + 1, nil }
			}
			h.restart()
			h.startEngine()
			wantRemoval := point != "replaced"
			assertStageHomeRetirement(t, h.st, stage, wantRemoval)
			if _, err := os.Stat(quarantine); !os.IsNotExist(err) {
				t.Errorf("quarantine survived recovery: %v", err)
			}
			if _, err := os.Stat(original); !os.IsNotExist(err) {
				t.Errorf("old marker still at home path: %v", err)
			}
			if point != "claimed" {
				if got, err := os.ReadFile(replacement); err != nil || string(got) != "new data" {
					t.Errorf("unrelated home changed: %q %v", got, err)
				}
			}
			for _, name := range []string{kept, filepath.Join(h.eng.StageDir(stage), "prompt.md"), filepath.Join(h.eng.StageDir(stage), "events.jsonl")} {
				if _, err := os.Stat(name); err != nil {
					t.Error(err)
				}
			}
			if n, err := h.eng.PruneStageHomesNow(ctx); n != 0 || err != nil {
				t.Fatalf("repeat retired a second time: %d %v", n, err)
			}
			assertStageHomeRetirement(t, h.st, stage, wantRemoval)
		})
	}
}

func assertStageHomeRetirement(t *testing.T, s *store.Store, stage int64, removed bool) {
	t.Helper()
	ctx := context.Background()
	var count, credited int
	err := s.DB().QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(json_extract(detail_json, '$.removed')), 0)
		FROM events WHERE subject_type = 'stage' AND subject_id = CAST(? AS TEXT) AND action = 'stage.home_retired'`, stage).
		Scan(&count, &credited)
	if err != nil || count != 1 || (credited == 1) != removed {
		t.Fatalf("retirement stage %d: events %d, credit %d, err %v", stage, count, credited, err)
	}
}

func TestStageHomeRetirementCrashHelper(t *testing.T) {
	args := flag.Args()
	if len(args) != 4 {
		return
	}
	marker, err := os.ReadFile(filepath.Join(args[1], "retirement-test-fixture"))
	if err != nil || string(marker) != "synthetic" || filepath.Base(args[0]) != "agentflow.db" {
		t.Fatal("expected the synthetic test database")
	}
	ctx := context.Background()
	s, err := store.Open(args[0])
	if err != nil {
		t.Fatal(err)
	}
	r, err := openStageHomeRetirement(args[1])
	if err != nil || r == nil {
		t.Fatalf("cannot lock synthetic stage root: %v", err)
	}
	stage, err := strconv.ParseInt(args[2], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	dir, info, err := r.stage(stage)
	if err != nil {
		t.Fatal(err)
	}
	home, err := r.home(dir, "home")
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.ClaimStageHome(ctx, store.StageHomeClaim{
		StageHomeCandidate: store.StageHomeCandidate{ID: stage, Finished: 1000},
		Directory:          stageHomeIdentity(info), Home: stageHomeIdentity(home), Reason: "manual",
	}, 1000)
	if err != nil || c.Event == 0 {
		t.Fatalf("claim = %+v, %v", c, err)
	}
	switch args[3] {
	case "claimed", "replaced":
	case "renamed":
		if err := r.renameHome(dir, c); err != nil {
			t.Fatal(err)
		}
	case "detached", "removed":
		moved, err := s.DetachStageHome(ctx, c, false, func() error { return r.renameHome(dir, c) })
		if err != nil || !moved {
			t.Fatalf("detach = %v, %v", moved, err)
		}
		if args[3] == "removed" {
			name := stageHomeQuarantine(c)
			quarantine, err := r.home(dir, name)
			if err != nil {
				t.Fatal(err)
			}
			if err := removeStageHomeDir(ctx, dir, name, r.volume, r.mount, quarantine); err != nil {
				t.Fatal(err)
			}
			if err := syncStageHomeDir(dir); err != nil {
				t.Fatal(err)
			}
		}
	default:
		t.Fatal("unknown interruption point")
	}
	os.Exit(87)
}
