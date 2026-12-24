package engine

import (
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

func longestIn(text string) int {
	most := 0
	for _, line := range strings.Split(text, "\n") {
		most = max(most, len(line))
	}
	return most
}

// A seat's reader cuts long lines off. Text is broken where a sentence ends, never inside a quoted text, and
// nothing is lost.
func TestLongLinesAreBrokenBetweenSentences(t *testing.T) {
	quoted := "Answer with `No plant. Try again.` and the text \"Not found. Sorry.\" exactly. "
	text := "A short line.\n\n" + strings.Repeat(quoted, 60) + "\n\tcode stays as it is"
	got := shortLines(text)
	if longestIn(got) > longestLine {
		t.Errorf("the longest line has %d characters", longestIn(got))
	}
	if strings.Join(strings.Fields(got), " ") != strings.Join(strings.Fields(text), " ") {
		t.Error("words were lost or changed")
	}
	if strings.Count(got, "`No plant. Try again.`") != 60 || strings.Count(got, "\"Not found. Sorry.\"") != 60 {
		t.Error("a quoted text was broken")
	}
	if !strings.HasPrefix(got, "A short line.\n\n") || !strings.HasSuffix(got, "\n\tcode stays as it is") {
		t.Error("lines that were short enough were changed")
	}
	if got := shortLines("no " + strings.Repeat("word ", 1000)); longestIn(got) > longestLine {
		t.Errorf("without sentences the longest line has %d characters", longestIn(got))
	}
	if solid := strings.Repeat("x", 3*longestLine); shortLines(solid) != solid {
		t.Error("a text without a space must stay whole")
	}
}

func TestATaskReachesTheWorkerInShortLines(t *testing.T) {
	var b strings.Builder
	writeTaskRequirements(&b, model.Task{TaskDef: model.TaskDef{Title: "Set up", Prompt: strings.Repeat("Write the type Loan with its fields. ", 200)}})
	if got := longestIn(b.String()); got > longestLine {
		t.Errorf("the longest line has %d characters", got)
	}
}

// A plan that goes back to a seat keeps every field; its long texts stand below it, in lines the seat can read.
func TestAnEarlierPlanCanBeRead(t *testing.T) {
	long := strings.Repeat("Write the type Loan with its fields. ", 200)
	plan := schema.PlanOut{Tasks: []schema.PlanTask{{ID: "T1", Title: "Set up", Prompt: long, Cluster: "loans", Setup: true}, {ID: "T2", Title: "Loans", Prompt: "Write loans.go."}}}
	got := planToRead(plan)
	if longestIn(got) > longestLine {
		t.Errorf("the longest line has %d characters", longestIn(got))
	}
	for _, want := range []string{`"cluster": "loans"`, `"setup": true`, "Write loans.go.", "## Prompt of T1", "Write the type Loan with its fields."} {
		if !strings.Contains(got, want) {
			t.Errorf("the plan to read lacks %q", want)
		}
	}
	if plan.Tasks[0].Prompt != long {
		t.Error("the plan itself was changed")
	}
	plan.Tasks[0].Prompt = promptBelow("T1")
	if got := strings.Join(fileProblems(t.TempDir(), plan, 8), "|"); !strings.Contains(got, "T1") || !strings.Contains(got, "in full") {
		t.Errorf("a plan that copies the pointer is told %q", got)
	}
}
