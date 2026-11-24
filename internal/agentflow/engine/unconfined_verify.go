package engine

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
	"cmd184psu/unified-webapp/internal/platform/config"
)

const unconfinedVerificationWait = "no eligible backend: unconfined verification requires an authorized worker model and owner-enabled backend"

type workerRequirements struct {
	dotnet           bool
	hostVerification bool
}

func (e *Engine) workerRequirements(project string, effort int64, task model.Task) workerRequirements {
	_, profile := e.unconfinedProfile(project, effort, task.Key)
	return workerRequirements{dotnet: dotnetTask(task), hostVerification: profile}
}

func hostVerificationCandidate(v *view, candidate store.Candidate) bool {
	for _, backend := range v.snap.Backends {
		if backend.Name == candidate.Backend {
			return backendGrantsUnconfined(backend, candidate.Model)
		}
	}
	return false
}

func backendGrantsUnconfined(backend store.Backend, model string) bool {
	if backend.Retired || !backend.UnconfinedVerification || !store.UnconfinedVerificationModel(backend.Name, model) {
		return false
	}
	for _, registered := range backend.Models {
		if registered.Model == model {
			return true
		}
	}
	return false
}

func validateUnconfinedProfiles(profiles []config.AgentflowVerificationProfile) error {
	type target struct {
		project string
		effort  int64
		task    string
	}
	seen := make(map[target]bool)
	for i, p := range profiles {
		digest, err := hex.DecodeString(p.SHA256)
		if p.Name == "" || p.Project == "" || p.Effort < 1 || p.Task == "" ||
			!filepath.IsAbs(p.Executable) || !filepath.IsAbs(p.Directory) ||
			(p.JSONOutput != "" && !filepath.IsAbs(p.JSONOutput)) ||
			err != nil || len(digest) != 32 || hex.EncodeToString(digest) != p.SHA256 ||
			p.TimeoutSec < 1 || p.TimeoutSec > 300 || strings.TrimSpace(p.CodeProvenance) == "" {
			return fmt.Errorf("engine: invalid unconfined verification profile %d", i+1)
		}
		if err := sandbox.ValidateVerificationInputs(p.TaskInputs); err != nil {
			return fmt.Errorf("engine: invalid input list for unconfined verification profile %d: %w", i+1, err)
		}
		if err := sandbox.ValidateVerificationPublication(p); err != nil {
			return fmt.Errorf("engine: invalid output configuration for unconfined verification profile %d: %w", i+1, err)
		}
		key := target{p.Project, p.Effort, p.Task}
		if seen[key] {
			return fmt.Errorf("engine: duplicate unconfined verification task profile %d", i+1)
		}
		seen[key] = true
	}
	return nil
}

func (e *Engine) unconfinedProfile(project string, effort int64, task string) (config.AgentflowVerificationProfile, bool) {
	for _, profile := range e.deps.UnconfinedVerificationProfiles {
		if profile.Project == project && profile.Effort == effort && profile.Task == task {
			return profile, true
		}
	}
	return config.AgentflowVerificationProfile{}, false
}

func (e *Engine) feedbackCommands(project store.Project, effort int64, worktree string) ([]verify.Argv, error) {
	commands, err := verify.Commands(project.FeedbackCmds, worktree)
	if err != nil {
		return nil, err
	}
	hasHostProfile := slices.ContainsFunc(e.deps.UnconfinedVerificationProfiles, func(profile config.AgentflowVerificationProfile) bool {
		return profile.Project == project.Slug && profile.Effort == effort
	})
	if hasHostProfile && slices.ContainsFunc(commands, isHostToolFeedback) {
		return nil, store.Invalid("feedback_cmds", "C# and Godot checks for this effort belong in its named host verification profile")
	}
	return commands, nil
}

func isHostToolFeedback(command verify.Argv) bool {
	name := strings.ToLower(filepath.Base(command[0]))
	switch name {
	case "dotnet", "dotnet.exe", "msbuild", "msbuild.exe", "godot", "godot4", "godot-mono", "godot_mono":
		return true
	default:
		return strings.HasPrefix(name, "godot_v")
	}
}

func (e *Engine) unconfinedWorker(ctx context.Context, c *chain, queueHash string) (model.Stage, bool, error) {
	if queueHash == "" {
		return model.Stage{}, false, nil
	}
	for i := len(c.stages) - 1; i >= 0; i-- {
		w := c.stages[i]
		if w.Role != "worker" {
			continue
		}
		if w.Attempt != c.att.ID || w.QueueHash != queueHash || w.State != model.StageDone || w.Outcome != OutcomePass ||
			!store.UnconfinedVerificationModel(w.Backend, w.Model) {
			return model.Stage{}, false, nil
		}
		b, err := e.deps.Store.GetBackend(ctx, w.Backend)
		if errors.Is(err, store.ErrNotFound) {
			return model.Stage{}, false, nil
		}
		if err != nil {
			return model.Stage{}, false, err
		}
		return w, backendGrantsUnconfined(b, w.Model), nil
	}
	return model.Stage{}, false, nil
}

func (e *Engine) unconfinedAttention(ctx context.Context) []AttentionItem {
	events, err := e.deps.Store.ListLatestEvents(ctx, "unconfined_verification", "", 20)
	if err != nil {
		return []AttentionItem{{Kind: "unconfined_verification", Message: "Host verification audit lookup failed"}}
	}
	var out []AttentionItem
	seen := make(map[string]bool)
	for _, event := range events {
		if seen[event.SubjectID] {
			continue
		}
		var detail unconfinedAudit
		if json.Unmarshal([]byte(event.DetailJSON), &detail) != nil {
			continue
		}
		seen[event.SubjectID] = true
		stage, _ := strconv.ParseInt(event.SubjectID, 10, 64)
		out = append(out, AttentionItem{
			Kind: "unconfined_verification", Project: detail.Project, Effort: detail.Effort, Task: detail.Task,
			Backend: detail.Backend, Stage: stage, Since: event.TS.UnixMilli(),
			Message: fmt.Sprintf("Host verification %s: %s (%s / %s)", detail.Result, detail.Profile, detail.Backend, detail.Model),
		})
	}
	return out
}

type unconfinedAudit struct {
	Project        string `json:"project"`
	Effort         int64  `json:"effort"`
	Attempt        int64  `json:"attempt"`
	QueueHash      string `json:"queue_hash"`
	Task           string `json:"task"`
	Profile        string `json:"profile"`
	Backend        string `json:"backend"`
	Model          string `json:"model"`
	Result         string `json:"result"`
	Reason         string `json:"reason"`
	CodeProvenance string `json:"code_provenance"`
	InputSHA256    string `json:"input_sha256,omitempty"`
}

func (e *Engine) hostVerificationWorktree(c *chain) (*os.Root, error) {
	if c.att.Worktree != e.taskWorktreePath(c.proj.Slug, c.eff.ID, c.task) {
		return nil, errors.New("host verification requires the current attempt's assigned worktree")
	}
	root, err := os.OpenRoot(e.worktreeRoot())
	if err != nil {
		return nil, errors.New("cannot open the task worktree root")
	}
	defer root.Close()
	rel := filepath.Join(c.proj.Slug, effortName(c.eff.ID), taskName(c.task))
	for parent := filepath.Dir(rel); parent != "."; parent = filepath.Dir(parent) {
		if info, err := root.Lstat(parent); err != nil || !info.IsDir() {
			return nil, errors.New("host verification requires an available, unlinked worktree parent")
		}
	}
	info, err := root.Lstat(rel)
	if err != nil || !info.IsDir() {
		return nil, errors.New("host verification requires an available, unlinked task worktree")
	}
	worktree, err := root.OpenRoot(rel)
	if err != nil {
		return nil, errors.New("cannot open the verification task worktree")
	}
	if opened, err := worktree.Stat("."); err != nil || !os.SameFile(info, opened) {
		worktree.Close()
		return nil, errors.New("verification task worktree changed while opening it")
	}
	return worktree, nil
}

func (e *Engine) verifyOnHost(ctx context.Context, c *chain, stage model.Stage, profile config.AgentflowVerificationProfile) (verify.Check, sandbox.UnconfinedResult, error) {
	check := verify.Check{Name: "unconfined_verification"}
	var result sandbox.UnconfinedResult
	if stage.Role != "verify" || stage.Attempt != c.att.ID {
		return check, result, errors.New("host verification requires the current attempt's verify stage")
	}
	worker, ok, err := e.unconfinedWorker(ctx, c, stage.QueueHash)
	if err != nil {
		return check, result, err
	}
	if !ok {
		check.Details = []string{"host verification requires an authorized worker model and enabled backend"}
		return check, result, nil
	}

	detail := unconfinedAudit{
		Project: c.proj.Slug, Effort: c.eff.ID, Attempt: c.att.ID, QueueHash: stage.QueueHash, Task: c.task.Key, Profile: profile.Name,
		Backend: worker.Backend, Model: worker.Model, Result: "started",
		Reason: "task has an owner-registered host verification profile", CodeProvenance: profile.CodeProvenance,
	}
	record := func(ctx context.Context, action string) error {
		return e.deps.Store.WithTx(ctx, func(tx *sql.Tx) error {
			_, err := store.AppendEvent(tx, "system", action, "unconfined_verification", strconv.FormatInt(stage.ID, 10), detail)
			return err
		})
	}
	if err := record(ctx, "unconfined_verification.started"); err != nil {
		return check, result, fmt.Errorf("record host verification: %w", err)
	}
	var worktree *os.Root
	if len(profile.TaskInputs) > 0 {
		worktree, err = e.hostVerificationWorktree(c)
		if err == nil {
			defer worktree.Close()
		}
	}
	if err == nil {
		result, err = sandbox.RunUnconfined(ctx, profile, e.deps.DataDir, worktree)
	}
	detail.InputSHA256 = result.InputSHA256
	detail.Result = "passed"
	check.Pass = err == nil
	if err != nil {
		detail.Result = "failed"
		if errors.Is(err, context.Canceled) {
			detail.Result = "canceled"
		} else if errors.Is(err, context.DeadlineExceeded) {
			detail.Result = "timed_out"
		}
		check.Details = []string{err.Error()}
	}
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return check, result, record(auditCtx, "unconfined_verification.finished")
}
