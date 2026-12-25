package engine

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// sharedFailures says in plain words which tasks stopped at the same check in the same way. One thing outside the
// work is then the likely cause, such as a setting of the project or a tool. A task counts only while its newest
// try is such a failure: once it is tried again or done, there is nothing to tell.
func sharedFailures(tasks []model.Task, status map[string]model.Status, attempts map[int64][]model.Attempt, stages map[int64][]model.Stage) []string {
	keys := map[string][]string{} // the tasks, by what went wrong
	check := map[string]string{}
	var found []string
	for _, t := range tasks {
		tries := attempts[t.ID]
		if len(tries) == 0 || status[t.Key].Done() {
			continue
		}
		newest := tries[len(tries)-1]
		if newest.Outcome != model.OutcomeFailed || !strings.HasPrefix(newest.Fingerprint, "v:") {
			continue
		}
		if len(keys[newest.Fingerprint]) == 0 {
			found = append(found, newest.Fingerprint)
			check[newest.Fingerprint] = failedCheckOf(stages[newest.ID])
		}
		keys[newest.Fingerprint] = append(keys[newest.Fingerprint], t.Key)
	}
	var messages []string
	for _, f := range found {
		if len(keys[f]) < 2 {
			continue
		}
		slices.Sort(keys[f])
		messages = append(messages, fmt.Sprintf("%s fail the same check in the same way%s. The cause is probably not their work, but a setting of the project or a tool.",
			strings.Join(keys[f], ", "), check[f]))
	}
	return messages
}

// failedCheckOf names the first failed check of a try, ready to stand at the end of a sentence.
func failedCheckOf(stages []model.Stage) string {
	for _, st := range slices.Backward(stages) {
		var report verify.VerifyReport
		if st.Role != "verify" || json.Unmarshal(st.Parsed, &report) != nil {
			continue
		}
		for _, c := range report.Checks {
			if !c.Pass {
				return ": " + c.Name
			}
		}
	}
	return ""
}
