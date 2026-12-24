package engine

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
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
	executable = filepath.Join(t.TempDir(), "fixture.test") // the test's own program may be writable for its group
	if err := errors.Join(os.WriteFile(executable, binary, 0o755), os.Chmod(executable, 0o755)); err != nil {
		t.Fatal(err)
	}
	profile := config.AgentflowVerificationProfile{
		Name: "fixture", Project: "game", Effort: 1, Task: "T001",
		Executable: executable, Directory: t.TempDir(), SHA256: fmt.Sprintf("%x", sha256.Sum256(binary)),
		Args: []string{"-test.run", "^$"}, TimeoutSec: 10, CodeProvenance: "Go test fixture",
		TaskInputs: []string{"fixture.json"},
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
	c.att.Worktree = e.taskWorktreePath(c.proj.Slug, c.eff.ID, c.task)
	if err := os.MkdirAll(c.att.Worktree, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(c.att.Worktree, "fixture.json"), `{"worker":true}`)
	expect := func(want bool) {
		t.Helper()
		check, _, err := e.verifyOnHost(ctx, c, stage, profile)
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
	var audit unconfinedAudit
	if err := json.Unmarshal([]byte(events[0].DetailJSON), &audit); err != nil || audit.Attempt != 11 || audit.QueueHash != "q" || len(audit.InputSHA256) != 64 {
		t.Fatalf("finished audit lacks input provenance: %+v, %v", audit, err)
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

func TestUnconfinedVerificationRejectsSandboxedHostFeedback(t *testing.T) {
	e := &Engine{deps: Deps{UnconfinedVerificationProfiles: []config.AgentflowVerificationProfile{{Project: "game", Effort: 2, Task: "T1"}}}}
	for _, command := range []string{"dotnet test", "/usr/bin/msbuild Game.csproj", "/opt/Godot_v4.4.1-stable_mono_linux.x86_64 --headless"} {
		project := store.Project{Slug: "game", FeedbackCmds: []string{command}}
		if _, err := e.feedbackCommands(project, 2, ""); err == nil {
			t.Errorf("host command was accepted as sandbox feedback: %s", command)
		}
		if got, err := e.feedbackCommands(project, 1, ""); err != nil || len(got) != 1 || got[0].String() != command {
			t.Errorf("feedback on an effort without a host profile = %v, %v", got, err)
		}
	}
	project := store.Project{Slug: "game", FeedbackCmds: []string{"go test ./..."}}
	if got, err := e.feedbackCommands(project, 2, ""); err != nil || len(got) != 1 || got[0].String() != "go test ./..." {
		t.Errorf("ordinary sandbox feedback = %v, %v", got, err)
	}
}

func TestUnconfinedOutputIsPublishedOnlyAfterVerifyPasses(t *testing.T) {
	ctx := context.Background()
	h := newStageHarness(t)
	f := h.attemptStage("alpha", "verify")
	outside := t.TempDir()
	data := t.TempDir()
	worktree := filepath.Join(data, "worktree")
	if err := os.Mkdir(worktree, 0o700); err != nil {
		t.Fatal(err)
	}
	const oldJSON = `{"attempt":1}`
	const newJSON = `{"attempt":2}`
	const producer = "#!/bin/sh\ncat \"$AF_VERIFICATION_INPUT_DIR/fixture.json\" > \"$AF_VERIFICATION_OUTPUT\"\n"
	executable := filepath.Join(outside, "producer")
	if err := os.WriteFile(executable, []byte(producer), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(worktree, "fixture.json"), newJSON)
	dest := filepath.Join(outside, "oracle.json")
	writeFile(t, dest, oldJSON)
	profile := config.AgentflowVerificationProfile{
		Executable: executable, Directory: outside, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(producer))),
		TimeoutSec: 10, TaskInputs: []string{"fixture.json"}, JSONOutput: dest,
	}
	root, err := os.OpenRoot(worktree)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	output, err := sandbox.RunUnconfined(ctx, profile, data, root)
	if err != nil {
		t.Fatal(err)
	}
	assert := func(want string) {
		t.Helper()
		body, err := os.ReadFile(dest)
		if err != nil || string(body) != want {
			t.Fatalf("oracle = %q, %v; want %s", body, err, want)
		}
	}
	assert(oldJSON)
	checks := []verify.Check{{Name: "unconfined_verification", Pass: true}, {Name: "feedback", Pass: false}}
	res, err := h.eng.reportResult(ctx, f.payload, verify.VerifyReport{Checks: checks}, true, output)
	if err != nil || res.Outcome != OutcomeRepair {
		t.Fatalf("failed feedback = %+v, %v; want repair", res, err)
	}
	assert(oldJSON)
	checks[1].Pass = true
	green := verify.VerifyReport{Checks: checks, Pass: true}
	res, err = h.eng.reportResult(ctx, f.payload, green, true, output)
	if err != nil || res.Outcome != OutcomePass {
		t.Fatalf("passed feedback = %+v, %v; want pass", res, err)
	}
	assert(newJSON)
	writeFile(t, dest, oldJSON)
	edited := model.TaskDef{Key: "T1", Phase: "P1", Title: "first", Prompt: "verify the next fixture", Acceptance: []string{"it works"}}
	q, err := h.st.EditTask(ctx, "t", f.payload.Effort, edited)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.ApproveQueue(ctx, "t", f.payload.Effort, q.Hash); err != nil {
		t.Fatal(err)
	}
	res, err = h.eng.reportResult(ctx, f.payload, green, true, output)
	if err != nil || res.Outcome != OutcomeDiscarded {
		t.Fatalf("stale verification = %+v, %v; want discarded", res, err)
	}
	assert(oldJSON)
}
