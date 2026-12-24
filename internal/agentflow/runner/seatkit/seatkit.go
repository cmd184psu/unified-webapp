// Package seatkit is what the seat runners share: the report a seat files when it finishes
// a stage, how that report becomes the final message the engine parses for the role, and the
// instructions that tell a seat how to file it. A seat is a person or an interactive agent
// that agentflow hands a stage to and waits for; it costs no tokens.
package seatkit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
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
	// NeedsFiles are files outside the task's list that the worker asks to change. The engine validates them.
	NeedsFiles json.RawMessage `json:"needs_files,omitempty"`
	// NoChangesReason says the files already satisfied the task.
	NoChangesReason string `json:"no_changes_reason,omitempty"`
	// Regression is the Go regression proof a worker supplies for runner-owned red/base and green/head checks.
	Regression *model.RegressionProof `json:"regression,omitempty"`
	// Reviewer fields: the verdict JSON the engine already expects.
	Verdict      string  `json:"verdict,omitempty"`
	Issues       []Issue `json:"issues,omitempty"`
	RepairPrompt string  `json:"repair_prompt,omitempty"`
	// Gaps is the answer shape of an acceptance or release review; it reads as issues.
	Gaps []Gap `json:"gaps,omitempty"`
	// Claims judges the claims of a research note.
	Claims json.RawMessage `json:"claims,omitempty"`
	// Output is the role's whole final object, for roles other than worker and reviewer.
	Output json.RawMessage `json:"output,omitempty"`
	// EndMarker is the check word from the last line of the task, proof the seat read that far.
	EndMarker string `json:"end_marker,omitempty"`
}

// Gap is one finding of an acceptance or release review.
type Gap struct {
	Requirement string `json:"requirement"`
	Evidence    string `json:"evidence"`
	Problem     string `json:"problem"`
	Fix         string `json:"fix"`
}

// reviewIssues is the issues of a review answer: its issues, then its gaps as issues.
func reviewIssues(r Report) []Issue {
	issues := append([]Issue{}, r.Issues...)
	for _, g := range r.Gaps {
		issues = append(issues, Issue{Description: g.Requirement + ": " + g.Problem + " (" + g.Evidence + ") Fix: " + g.Fix, Severity: "major"})
	}
	return issues
}

// liftEndMarker takes the check word out of "output": seats copy it into the role's own object, beside or instead of
// the top level, and the role's schema refuses a field it does not know.
func liftEndMarker(r *Report) {
	var out map[string]json.RawMessage
	if json.Unmarshal(r.Output, &out) != nil {
		return
	}
	word, ok := out["end_marker"]
	if !ok {
		return
	}
	if r.EndMarker == "" {
		_ = json.Unmarshal(word, &r.EndMarker) // not a string: stays empty and is refused as missing
	}
	delete(out, "end_marker")
	if rest, err := json.Marshal(out); err == nil {
		r.Output = rest
	}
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
		if word, ok := raw["end_marker"]; ok {
			_ = json.Unmarshal(word, &r.EndMarker) // not a string: stays empty and is refused as missing
			delete(raw, "end_marker")
			rest, err := json.Marshal(raw)
			if err != nil {
				return r, fmt.Errorf("seat report is not JSON: %w", err)
			}
			b = rest
		}
		r.Output = json.RawMessage(b)
		return r, nil
	}

	if err := json.Unmarshal(statusRaw, &r.Status); err != nil {
		// The status key is present but not a string.
		return r, fmt.Errorf("seat report: status must be %s, %s or %s.\nExpected key %q with one of %v.",
			StatusDone, StatusQuestion, StatusBlocked, "status", ReportStatuses)
	}
	r.Status = strings.ToLower(strings.TrimSpace(r.Status))

	// blocked may be a JSON boolean: false becomes empty, true becomes "true".
	// Any other non-string type is an error.
	if rawBlocked, ok := raw["blocked"]; ok {
		trimmed := bytes.TrimSpace(rawBlocked)
		switch {
		case len(trimmed) > 0 && trimmed[0] == '"':
			var s string
			if err := json.Unmarshal(trimmed, &s); err != nil {
				return r, fmt.Errorf("seat report: blocked must be a string or boolean")
			}
			r.Blocked = s
		case bytes.Equal(trimmed, []byte("true")):
			r.Blocked = "true"
		case bytes.Equal(trimmed, []byte("false")):
			r.Blocked = ""
		default:
			return r, fmt.Errorf("seat report: blocked must be a string or boolean")
		}
	}

	// Restore the full report from bytes so unknown fields and the output key survive.
	// Strip "blocked" first so a boolean value does not break the struct unmarshal.
	rest := make(map[string]json.RawMessage, len(raw))
	for k, v := range raw {
		if k == "blocked" {
			continue
		}
		rest[k] = v
	}
	restBytes, err := json.Marshal(rest)
	if err != nil {
		return r, fmt.Errorf("seat report is not JSON: %w", err)
	}
	if err := json.Unmarshal(restBytes, &r); err != nil {
		return r, fmt.Errorf("seat report is not JSON: %w", err)
	}
	r.Status = strings.ToLower(strings.TrimSpace(r.Status))
	liftEndMarker(&r)

	switch r.Status {
	case StatusDone, StatusBlocked:
	case StatusQuestion:
		if strings.TrimSpace(r.Question) == "" {
			return r, errors.New("seat report: a question needs the question text")
		}
	default:
		return r, fmt.Errorf(
			"seat report: status must be %s, %s or %s.\nExpected key %q with one of %v, got %q.",
			StatusDone, StatusQuestion, StatusBlocked, "status", ReportStatuses, r.Status,
		)
	}
	return r, nil
}

// Final renders a done or blocked report as the role's final message, in exactly the shape the
// engine's strict parsing takes (schema.WorkerOut, schema.ReviewOut, or the role's own object).
func Final(role string, r Report) (string, error) {
	summary := strings.TrimSpace(r.Summary)
	if summary == "" {
		summary = "the seat reported " + r.Status
	}
	var out any
	switch role {
	case "worker", "cleanup":
		w := map[string]any{"summary": summary, "files_changed": nonNil(r.FilesChanged), "learnings": nonNil(r.Learnings)}
		if r.Status == StatusBlocked {
			w["blocked"] = firstNonEmpty(r.Blocked, summary)
		}
		if len(r.NeedsFiles) > 0 {
			w["needs_files"] = r.NeedsFiles
		}
		if r.NoChangesReason != "" {
			w["no_changes_reason"] = r.NoChangesReason
		}
		if r.Regression != nil {
			w["regression"] = r.Regression
		}
		out = w
	case "reviewer":
		found := reviewIssues(r)
		issues := make([]map[string]any, 0, len(found))
		for _, i := range found {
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
			break
		}
		verdict := strings.ToLower(strings.TrimSpace(r.Verdict))
		switch {
		case verdict == "pass":
		case verdict == "repair" || verdict == "gaps" || strings.HasPrefix(verdict, "changes"):
			verdict = "repair"
		default:
			return "", fmt.Errorf("seat review: verdict must be pass or repair, got %q", r.Verdict)
		}
		rv["verdict"] = verdict
		repair := strings.TrimSpace(r.RepairPrompt)
		if verdict == "repair" && repair == "" {
			var b strings.Builder
			b.WriteString("Fix what the reviewing seat found: " + summary)
			for _, i := range found {
				b.WriteString("\n- " + i.Description)
			}
			repair = b.String()
		}
		rv["repair_prompt"] = repair
		if len(r.Claims) > 0 {
			rv["claims"] = r.Claims
		}
		out = rv
	default:
		if len(r.Output) == 0 {
			return "", fmt.Errorf("seat report for a %s stage needs the role's object in \"output\"", role)
		}
		return string(r.Output), nil
	}
	b, err := json.Marshal(out)
	return string(b), err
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
		b.WriteString("Finished reviewing (verdict is \"pass\" or \"repair\"; severity is minor, major or blocker; if you cannot judge, use the blocked form below and never invent a verdict):\n```json\n{\"status\":\"done\",\"verdict\":\"pass\",\"summary\":\"why\",\"issues\":[{\"description\":\"...\",\"severity\":\"major\",\"file\":\"a.go\",\"line\":12}],\"repair_prompt\":\"what to fix, when repair\"}\n```\n")
	default:
		b.WriteString("Finished: `{\"status\":\"done\",\"output\":{ ...the JSON object the instructions above ask for... }}`\n")
	}
	// No way to ask is offered: a run is unattended, and a seat that could ask stopped it to ask what it could decide.
	b.WriteString("Nobody is there to answer questions, so do not ask one. Where the task leaves a choice, make it, keep to the task's rules, and say what you chose in the summary.\n\n")
	if role == "worker" || role == "cleanup" {
		b.WriteString("If you need to change a file the task does not name, finish what you can, report done, and add `\"needs_files\":[{\"path\":\"the/file\",\"reason\":\"why\"}]`.\n\n")
	}
	b.WriteString("You cannot do the task at all:\n```json\n{\"status\":\"blocked\",\"blocked\":\"the exact reason\"}\n```\n")
	return b.String()
}
