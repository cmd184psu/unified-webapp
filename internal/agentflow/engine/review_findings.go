package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// reviewFindingsFile is where the temporary save_critic_findings option keeps each work review's issues.
const reviewFindingsFile = "critic-findings.jsonl"

// saveReviewFindings is the temporary save_critic_findings option (owner, 2026-12-21; D1). While it is on,
// a finished work review appends one line with its issues, so the recurring minor findings can be studied:
// a finished or abandoned effort's rows are deleted, and nothing else keeps them. Best effort: a failure
// here never affects the attempt. A stage is written once, even when the chain is advanced again.
func (e *Engine) saveReviewFindings(ctx context.Context, taskKey string, last model.Stage) {
	if e.deps.DataDir == "" || len(last.Parsed) == 0 {
		return
	}
	if s, err := e.deps.Store.GetSettings(ctx); err != nil || !s.SaveCriticFindings {
		return
	}
	var out struct {
		Verdict string `json:"verdict"`
		Issues  []any  `json:"issues"`
	}
	if json.Unmarshal(last.Parsed, &out) != nil {
		return
	}
	line, err := json.Marshal(map[string]any{
		"stage": last.ID, "task": taskKey, "time": time.Now().UTC().Format(time.RFC3339),
		"backend": last.Backend, "model": last.Model, "verdict": out.Verdict, "issues": out.Issues,
	})
	if err != nil {
		return
	}
	path := filepath.Join(e.deps.DataDir, reviewFindingsFile)
	if old, err := os.ReadFile(path); err == nil && bytes.Contains(old, []byte(fmt.Sprintf(`"stage":%d,`, last.ID))) {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(line, '\n'))
}
