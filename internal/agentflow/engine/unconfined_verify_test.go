package engine

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/platform/config"
)

func TestUnconfinedVerificationRecordsAuthorizedRun(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	s, err := store.Open(filepath.Join(data, "agentflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CreateBackend(ctx, "test", store.Backend{
		Name: "grok", APIType: "grok", Slots: 1,
		Models: []store.BackendModel{{Model: "grok-4.7"}},
	}); err != nil {
		t.Fatal(err)
	}

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	profile := config.AgentflowVerificationProfile{
		Name: "fixture", Project: "game", Effort: 1, Task: "T001",
		Executable: executable, Directory: t.TempDir(), SHA256: fmt.Sprintf("%x", sha256.Sum256(binary)),
		Args: []string{"-test.run", "^$"}, TimeoutSec: 10, CodeProvenance: "Go test fixture",
	}
	e := &Engine{deps: Deps{Store: s, DataDir: data, UnconfinedVerificationProfiles: []config.AgentflowVerificationProfile{profile}}}
	c := &chain{
		proj: store.Project{Slug: profile.Project},
		eff:  model.Effort{ID: profile.Effort},
		task: model.Task{TaskDef: model.TaskDef{Key: profile.Task}},
		att:  model.Attempt{ID: 11},
		stages: []model.Stage{
			{Attempt: 11, Role: "worker", QueueHash: "q", State: model.StageDone, Outcome: OutcomePass, Backend: "grok", Model: "grok-4.7"},
		},
	}
	stage := model.Stage{ID: 12, Role: "verify", Attempt: 11, QueueHash: "q"}
	expect := func(want bool) {
		t.Helper()
		check, err := e.verifyOnHost(ctx, c, stage, profile)
		if err != nil || check.Pass != want {
			t.Fatalf("verifyOnHost = %+v, %v; want pass=%v", check, err, want)
		}
	}
	expect(false)
	if err := s.SetUnconfinedVerification(ctx, "test", "grok", true); err != nil {
		t.Fatal(err)
	}
	c.stages[0].QueueHash = "wrong"
	expect(false)
	c.stages[0].QueueHash = "q"
	c.stages[0].Model = "grok-4.7-other"
	expect(false)
	c.stages[0].Model = "grok-4.7"
	expect(true)

	events, err := s.ListLatestEvents(ctx, "unconfined_verification", "12", 10)
	if err != nil || len(events) != 2 {
		t.Fatalf("audit = %v, %v; want two events for the one authorized command", events, err)
	}
	if events[0].Action != "unconfined_verification.finished" || events[1].Action != "unconfined_verification.started" {
		t.Fatalf("unexpected audit order: %s, %s", events[0].Action, events[1].Action)
	}
	attention := e.unconfinedAttention(ctx)
	if len(attention) != 1 || attention[0].Stage != 12 || attention[0].Kind != "unconfined_verification" {
		t.Fatalf("attention = %+v; want one host check", attention)
	}
	if err := s.SetUnconfinedVerification(ctx, "test", "grok", false); err != nil {
		t.Fatal(err)
	}
	expect(false)
}
