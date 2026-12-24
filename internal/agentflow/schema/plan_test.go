package schema

import (
	"encoding/json"
	"strings"
	"testing"
)

const (
	planHead  = `{"approach":"a","tasks":[{"id":"T1","title":"t","prompt":"p","files_touched":["a.go"]}],`
	planTests = `"tests":[{"requirement":"3.1","task":"T1","file":"a_test.go","name":"TestA","shows":"s"}]`
)

// A planner's reply is questions, or a whole plan. Anything else names what is missing.
func TestParsePlan(t *testing.T) {
	task := func(title, extra string) string {
		return `{"approach":"a","tasks":[{"id":"T3","title":"` + title + `","prompt":"p","files_touched":["a.go"]` + extra + `}],` + planTests + `}`
	}
	for name, tc := range map[string]struct{ in, want string }{
		"a plan":                         {planHead + planTests + `}`, ""},
		"questions alone":                {`{"questions":[{"kind":"missing","problem":"p","lines":[],"changes":[{"requirement":"3.9","text":"t"}]}]}`, ""},
		"nothing":                        {`{}`, "approach"},
		"no tests":                       {planHead + `"tests":[]}`, "tests: needs an entry for every requirement"},
		"a test with no name or reason":  {planHead + `"tests":[{"requirement":"3.1","task":"T1","shows":"s"}]}`, "requirement 3.1 needs the file and name"},
		"a reason instead of a test":     {planHead + `"tests":[{"requirement":"3.1","task":"T1","shows":"s","cannot_test":"it is a language choice"}]}`, ""},
		"a reason and nothing else":      {planHead + `"tests":[{"requirement":"3.1","task":"T1","cannot_test":"it is a language choice"}]}`, ""},
		"a conflict with no lines":       {`{"questions":[{"kind":"conflict","problem":"p","changes":[{"requirement":"1","text":"t"}]}]}`, "questions[0].lines"},
		"a question without new wording": {`{"questions":[{"kind":"missing","problem":"p","changes":[]}]}`, "questions[0].changes"},
		"a command in a task":            {task("t", `,"verify":"go test"`), "verify"},
		"an unknown toolchain":           {task("t", `,"toolchains":["gcc"]`), "unknown toolchain"},
		"a task that only runs tests":    {task("Verify all tests pass", ""), "that is automatic"},
		"a task that adds tests":         {task("Add parser tests", ""), ""},
	} {
		_, err := ParsePlan(json.RawMessage(tc.in), false)
		if (tc.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
	if _, err := ParsePlan(json.RawMessage(planHead+planTests+`}`), true); err == nil || !strings.Contains(err.Error(), "premortem") {
		t.Errorf("a deliberate plan without a pre-mortem = %v", err)
	}
}

// The planner gets one chance to correct its answer, so it hears of every fault at once.
func TestParsePlanNamesEveryFault(t *testing.T) {
	in := `{"approach":"a","tasks":[{"id":"T1","title":"","prompt":"p","files_touched":["a.go"]},{"id":"T2","title":"t","prompt":"","files_touched":["b.go"]}],` +
		`"tests":[{"requirement":"3.1","task":"T1","file":"a_test.go","name":"TestA"}]}`
	_, err := ParsePlan(json.RawMessage(in), false)
	for _, want := range []string{"tasks[0].title", "tasks[1].prompt", "tests[0].shows"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not name %s: %v", want, err)
		}
	}
}

func TestPlanReviewNeedsTheWordsItRestsOn(t *testing.T) {
	if _, err := Parse[PlanReviewOut](json.RawMessage(`{"summary":"","issues":[],"questions":[]}`)); err != nil {
		t.Error(err)
	}
	_, err := Parse[PlanReviewOut](json.RawMessage(`{"issues":[{"requirement":"3.1","quote":"","problem":"p"}]}`))
	if err == nil || !strings.Contains(err.Error(), "issues[0].quote") {
		t.Errorf("an issue without a quote = %v", err)
	}
}
