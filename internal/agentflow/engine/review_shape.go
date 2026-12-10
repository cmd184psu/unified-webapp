package engine

import (
	"encoding/json"
	"fmt"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

// reviewShaped is what a seat reviewer answers for any review stage: the task
// reviewer's object. An acceptance or release review wants gaps instead.
type reviewShaped struct {
	Verdict      string `json:"verdict"`
	Summary      string `json:"summary"`
	RepairPrompt string `json:"repair_prompt"`
	Issues       []struct {
		Description string `json:"description"`
		Severity    string `json:"severity"`
		File        string `json:"file"`
		Line        int    `json:"line"`
	} `json:"issues"`
}

// acceptanceFromReview turns a task-review-shaped answer into the acceptance
// shape: a pass stays a pass, a repair becomes one gap per issue.
func acceptanceFromReview(raw json.RawMessage) (json.RawMessage, error) {
	var r reviewShaped
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	verdict := strings.ToLower(strings.TrimSpace(r.Verdict))
	if verdict == "pass" {
		return json.Marshal(schema.AcceptanceOut{Verdict: "pass", Summary: r.Summary})
	}
	if verdict != "repair" || len(r.Issues) == 0 {
		return nil, fmt.Errorf("not a review answer: verdict %q with %d issues", r.Verdict, len(r.Issues))
	}
	out := schema.AcceptanceOut{Verdict: "gaps", Summary: r.Summary}
	for _, issue := range r.Issues {
		out.Gaps = append(out.Gaps, gapFromIssue(issue.Description, issue.File, issue.Line, r.RepairPrompt))
	}
	return json.Marshal(out)
}

func gapFromIssue(description, file string, line int, fix string) schema.Gap {
	gap := schema.Gap{Requirement: "review finding", Evidence: "reviewer finding", Problem: description, Fix: fix}
	if fix == "" {
		gap.Fix = "Fix: " + description
	}
	if file != "" {
		gap.Evidence = file
		gap.Files = []string{file}
		if line > 0 {
			gap.Evidence = fmt.Sprintf("%s:%d", file, line)
		}
	}
	return gap
}
