// Package seatkit is what the seat runners share: the report a seat writes when it finishes
// a stage, the helper that turns it into the role's final message, and the instructions that
// tell a seat how to file it. A seat is a person or an interactive agent that agentflow hands
// a stage to and waits for; it costs no tokens.
package seatkit

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Report statuses.
const (
	StatusDone     = "done"
	StatusQuestion = "question"
	StatusBlocked  = "blocked"
)

// Issue is one problem a reviewing seat found.
type Issue struct {
	Description string `json:"description"`
	Severity    string `json:"severity,omitempty"`
	File        string `json:"file,omitempty"`
	Line        int    `json:"line,omitempty"`
}

// ReportStatuses is the ordered set of statuses an engine accepts.
var ReportStatuses = []string{StatusDone, StatusQuestion, StatusBlocked}

// Report is what a seat writes when it stops: RESULT.json for a terminal seat.
type Report struct {
	Status   string `json:"status"`
	Summary  string `json:"summary,omitempty"`
	Question string `json:"question,omitempty"`
	Blocked  string `json:"blocked,omitempty"`
	// Worker fields. Branch and Commit are informational: the engine commits the worktree.
	Branch       string   `json:"branch,omitempty"`
	Commit       string   `json:"commit,omitempty"`
	FilesChanged []string `json:"files_changed,omitempty"`
	Learnings    []string `json:"learnings,omitempty"`
	// NoChangesReason says the files already satisfied the task.
	NoChangesReason string `json:"no_changes_reason,omitempty"`
	// Reviewer fields: the verdict JSON the engine already expects.
	Verdict      string  `json:"verdict,omitempty"`
	Issues       []Issue `json:"issues,omitempty"`
	RepairPrompt string  `json:"repair_prompt,omitempty"`
	// Output is the role's whole final object, for roles other than worker and reviewer.
	Output json.RawMessage `json:"output,omitempty"`
}

// ParseReport reads a seat report. Unknown fields are allowed so a seat can leave notes.
func ParseReport(b []byte) (Report, error) {
	if b == nil {
		return Report{}, fmt.Errorf("seat report is not JSON: empty input")
	}

	var r Report
	// Read the raw object so we can detect a missing status key without losing unknown fields.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return r, fmt.Errorf("seat report is not JSON: %w", err)
	}
	if raw == nil {
		return r, fmt.Errorf("seat report is not JSON: empty input")
	}
	statusRaw, hasStatus := raw["status"]

	if !hasStatus {
		// A bare role object (a JSON object with no status key) is a done report: keep the whole
		// object as the role's final Output.
		r.Status = StatusDone
		r.Output = json.RawMessage(b)
		return r, nil
	}

	if err := json.Unmarshal(statusRaw, &r.Status); err != nil {
		// The status key is present but not a string.
		return r, fmt.Errorf("seat report: status must be %s, %s or %s.\nExpected key %q with one of %v.",
			StatusDone, StatusQuestion, StatusBlocked, "status", ReportStatuses)
	}
	r.Status = strings.ToLower(strings.TrimSpace(r.Status))

	// Restore the full report from bytes so unknown fields and the output key survive.
	if err := json.Unmarshal(b, &r); err != nil {
		return r, fmt.Errorf("seat report is not JSON: %w", err)
	}
	r.Status = strings.ToLower(strings.TrimSpace(r.Status))

	switch r.Status {
	case StatusDone, StatusBlocked:
		return r, nil
	case StatusQuestion:
		if strings.TrimSpace(r.Question) == "" {
			return r, errors.New("seat report: a question needs the question text")
		}
		return r, nil
	default:
		return r, fmt.Errorf(
			"seat report: status must be %s, %s or %s.\nExpected key %q with one of %v, got %q.",
			StatusDone, StatusQuestion, StatusBlocked, "status", ReportStatuses, r.Status,
		)
	}
}

// Final renders a done or blocked report as the role's final message, in exactly the shape the
// engine's strict parsing takes (schema.WorkerOut, schema.ReviewOut, or the role's own object).
func Final(role string, r Report) (string, error) {
	summary := strings.TrimSpace(r.Summary)
	if summary == "" {
		summary = "the seat reported " + r.Status
	}
	if r.Status != StatusDone && r.Status != StatusBlocked && r.Status != StatusQuestion {
		return "", fmt.Errorf("seat report: unexpected status %q", r.Status)
	}

	var final any
	switch role {
	case "worker", "cleanup":
		w := map[string]any{
			"summary":       summary,
			"files_changed": nonNil(r.FilesChanged),
			"learnings":     nonNil(r.Learnings),
		}
		if r.Status == StatusBlocked {
			w["blocked"] = firstNonEmpty(r.Blocked, summary)
		}
		if r.NoChangesReason != "" {
			w["no_changes_reason"] = r.NoChangesReason
		}
		final = w
	case "reviewer":
		issues := make([]map[string]any, 0, len(r.Issues))
		for _, i := range r.Issues {
			sev := strings.ToLower(strings.TrimSpace(i.Severity))
			switch sev {
			case "minor", "major", "blocker":
			case "critical":
				sev = "blocker"
			default:
				sev = "major"
			}
			m := map[string]any{"description": i.Description, "severity": sev}
			if i.File != "" {
				m["file"] = i.File
			}
			if i.Line > 0 {
				m["line"] = i.Line
			}
			issues = append(issues, m)
		}
		rv := map[string]any{"summary": summary, "issues": issues}
		if r.Status == StatusBlocked {
			rv["blocked"] = firstNonEmpty(r.Blocked, summary)
		} else {
			verdict := strings.ToLower(strings.TrimSpace(r.Verdict))
			switch {
			case verdict == "pass":
			case verdict == "repair" || strings.HasPrefix(verdict, "changes"):
				verdict = "repair"
			default:
				return "", fmt.Errorf("seat review: verdict must be pass or repair, got %q", r.Verdict)
			}
			rv["verdict"] = verdict
			repair := strings.TrimSpace(r.RepairPrompt)
			if verdict == "repair" && repair == "" {
				var b strings.Builder
				b.WriteString("Fix what the reviewing seat found: " + summary)
				for _, i := range r.Issues {
					b.WriteString("\n- " + i.Description)
				}
				repair = b.String()
			}
			rv["repair_prompt"] = repair
		}
		final = rv
	default:
		if len(r.Output) == 0 {
			return "", fmt.Errorf("seat report for a %s stage needs the role's object in \"output\"", role)
		}
		return string(r.Output), nil
	}
	b, err := json.Marshal(final)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// Instructions is the closing section of a seat's prompt: where to write the report and
// what to put in it for the stage's role.
func Instructions(role, resultPath string) string {
	var b strings.Builder
	b.WriteString("\n\n---\n## How to finish (agentflow seat)\n\n")
	b.WriteString("You are working as an agentflow seat. Do not commit, push or switch branches: leave your changes in the working tree, agentflow commits them and runs its own verify and review.\n\n")
	fmt.Fprintf(&b, "When you stop, write the file `%s` with ONE JSON object, then stop and wait.\n\n", resultPath)
	switch role {
	case "worker", "cleanup":
		b.WriteString("Finished:\n```json\n{\"status\":\"done\",\"summary\":\"what you did\",\"files_changed\":[\"path/one.go\"],\"branch\":\"<branch>\",\"commit\":\"\"}\n```\n")
	case "reviewer":
		b.WriteString("Finished reviewing (verdict is \"pass\" or \"repair\"; severity is minor, major or blocker):\n```json\n{\"status\":\"done\",\"verdict\":\"pass\",\"summary\":\"why\",\"issues\":[{\"description\":\"...\",\"severity\":\"major\",\"file\":\"a.go\",\"line\":12}],\"repair_prompt\":\"what to fix, when repair\"}\n```\n")
	default:
		b.WriteString("Finished: `{\"status\":\"done\",\"output\":{ ...the JSON object the instructions above ask for... }}`\n")
	}
	b.WriteString("\nYou need the owner to decide something before you can go on:\n```json\n{\"status\":\"question\",\"question\":\"the exact question\"}\n```\nThe answer is typed into this session; carry on when it arrives, and write the file again when you stop.\n\n")
	b.WriteString("You cannot do the task at all:\n```json\n{\"status\":\"blocked\",\"blocked\":\"the exact reason\"}\n```\n")
	return b.String()
}
