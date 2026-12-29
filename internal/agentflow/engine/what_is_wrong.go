package engine

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// whatIsWrong tells a writer what the checks found, each point on a line of its own (T15).
func whatIsWrong(raw json.RawMessage) string {
	var rep verify.VerifyReport
	if json.Unmarshal(raw, &rep) != nil {
		return "\n### What the checks said\n\n" + string(raw) + "\n"
	}
	points := pointsOf(rep)
	if len(points) == 0 {
		return "\n### The checks\n\nThe checks passed.\n" + reportNotes(rep)
	}
	return fmt.Sprintf("\n### What the checks found wrong: %d points\n\nCorrect every one of them. One that is left sends the work back again.\n\n- %s\n",
		len(points), strings.Join(points, "\n- ")) + reportNotes(rep)
}

// pointsOf are the details of the checks that failed, each once.
func pointsOf(rep verify.VerifyReport) []string {
	var out []string
	for _, c := range rep.Checks {
		if c.Pass {
			continue
		}
		if len(c.Details) == 0 {
			out = append(out, fmt.Sprintf("the check %q failed", c.Name))
		}
		out = append(out, c.Details...)
	}
	for _, f := range rep.NewFailures {
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

func reportNotes(rep verify.VerifyReport) string {
	if len(rep.Warnings) == 0 {
		return ""
	}
	return "\nNotes, which send nothing back:\n\n- " + strings.Join(rep.Warnings, "\n- ") + "\n"
}
