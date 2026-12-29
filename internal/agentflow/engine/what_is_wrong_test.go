package engine

import (
	"encoding/json"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

func wrongIn(t *testing.T, rep verify.VerifyReport) string {
	t.Helper()
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	return whatIsWrong(raw)
}

// T15: a writer reads every point that is wrong on a line of its own. On 28 December one overlooked eight functions
// without a test, because they stood in one long line of JSON.
func TestWhatIsWrongIsAList(t *testing.T) {
	got := wrongIn(t, verify.VerifyReport{NewFailures: []string{"go test|a|TestA", "a.go:3: closure"}, Checks: []verify.Check{{Name: "scope", Pass: true, Details: []string{"fine"}},
		{Name: "lint", Details: []string{"a.go:3: closure", "a.go:9: lend has no test"}}, {Name: "pages"}}})
	want := "- a.go:3: closure\n- a.go:9: lend has no test\n- the check \"pages\" failed\n- go test|a|TestA\n"
	if !strings.Contains(got, want) || strings.Contains(got, "fine") || strings.Contains(got, "{") {
		t.Errorf("got %q, want the list %q", got, want)
	}
	if !strings.Contains(got, "4 points") {
		t.Errorf("it does not say how many there are: %q", got)
	}
}

func TestWhatIsWrongWhenTheChecksPassed(t *testing.T) {
	if got := wrongIn(t, verify.VerifyReport{Pass: true, Checks: []verify.Check{{Name: "lint", Pass: true}}}); !strings.Contains(got, "The checks passed") || strings.Contains(got, "- ") {
		t.Errorf("got %q", got)
	}
	if got := whatIsWrong(json.RawMessage(`"odd"`)); !strings.Contains(got, `"odd"`) {
		t.Errorf("a report that cannot be read is shown as it is: %q", got)
	}
}

func TestPointsOf(t *testing.T) {
	got := pointsOf(verify.VerifyReport{Checks: []verify.Check{{Name: "a", Details: []string{"x"}}}, NewFailures: []string{"x", "y"}})
	if strings.Join(got, " ") != "x y" {
		t.Errorf("got %q, want each point once", got)
	}
}

func TestReportNotesAreApartFromWhatIsWrong(t *testing.T) {
	got := wrongIn(t, verify.VerifyReport{Checks: []verify.Check{{Name: "a", Details: []string{"x"}}}, Warnings: []string{"scratch.txt is not kept"}})
	if !strings.Contains(got, "1 points") || !strings.HasSuffix(got, "Notes, which send nothing back:\n\n- scratch.txt is not kept\n") {
		t.Errorf("got %q", got)
	}
	if reportNotes(verify.VerifyReport{}) != "" {
		t.Error("without a note there is nothing to say")
	}
}
