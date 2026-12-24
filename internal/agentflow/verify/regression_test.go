package verify

import (
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

func TestGoRegressionEvidence(t *testing.T) {
	const run = `{"Action":"run","Test":"TestBeakers"}` + "\n"
	const base = run + `{"Action":"output","Test":"TestBeakers","Output":"    beakers_test.go:12: got 2, want 1\n"}` + "\n" + `{"Action":"fail","Test":"TestBeakers"}` + "\n" + `{"Action":"fail"}`
	const head = run + `{"Action":"pass","Test":"TestBeakers"}` + "\n" + `{"Action":"pass"}`
	proof := model.RegressionProof{File: "city/beakers_test.go", Test: "TestBeakers", Failure: "got 2, want 1"}
	for _, tc := range []struct {
		name, output string
		exit         int
		red, valid   bool
	}{
		{"assertion on base", base, 1, true, true},
		{"passing on head", head, 0, false, true},
		{"passing on base", head, 0, true, false},
		{"base skip", run + `{"Action":"skip","Test":"TestBeakers"}` + "\n" + `{"Action":"pass"}`, 0, true, false},
		{"assertion on head", base, 1, false, false},
		{"head skip", strings.Replace(head, `"pass"`, `"skip"`, 1), 0, false, false},
		{"head no tests", `{"Action":"pass"}`, 0, false, false},
		{"base build failure", `{"Action":"build-fail"}`, 1, true, true},
		{"base compile error text", "city/beakers.go:3:2: undefined: beakers\n", 1, true, true},
		{"base panic", strings.Replace(base, "    beakers_test.go:12: got 2", "panic: got 2", 1), 1, true, true},
		{"base plain log", strings.Replace(base, "    beakers_test.go:12: ", "", 1), 1, true, true},
		{"base wrong assertion", strings.Replace(base, "got 2", "got 3", 1), 1, true, true},
		{"assertion outside selected test", strings.Replace(base, `"output","Test":"TestBeakers"`, `"output","Test":"TestOther"`, 1), 1, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckGoRegression(CommandResult{Output: tc.output, ExitCode: tc.exit}, proof, tc.red)
			if (err == nil) != tc.valid {
				t.Fatalf("valid = %v, got %v", tc.valid, err)
			}
		})
	}
}

func TestGoRegressionFailureTextIsOptional(t *testing.T) {
	run := `{"Action":"run","Test":"TestBeakers"}` + "\n"
	base := "city/beakers.go:3:2: undefined: beakers\n"
	head := run + `{"Action":"pass","Test":"TestBeakers"}` + "\n" + `{"Action":"pass"}`
	proof := model.RegressionProof{File: "city/beakers_test.go", Test: "TestBeakers"}
	if err := proof.Validate(); err != nil {
		t.Fatalf("failure text must be optional: %v", err)
	}
	if err := CheckGoRegression(CommandResult{Output: base, ExitCode: 1}, proof, true); err != nil {
		t.Fatalf("base with no failure text must pass any failure reason: %v", err)
	}
	if err := CheckGoRegression(CommandResult{Output: head, ExitCode: 0}, proof, false); err != nil {
		t.Fatalf("head pass must pass: %v", err)
	}
}

func TestGoRegressionReason(t *testing.T) {
	run := `{"Action":"run","Test":"TestBeakers"}` + "\n"
	base := run + `{"Action":"output","Test":"TestBeakers","Output":"    beakers_test.go:12: got 2, want 1"}` + "\n" + `{"Action":"fail","Test":"TestBeakers"}` + "\n" + `{"Action":"fail"}`
	head := run + `{"Action":"pass","Test":"TestBeakers"}` + "\n" + `{"Action":"pass"}`
	proof := model.RegressionProof{File: "city/beakers_test.go", Test: "TestBeakers", Failure: "got 2, want 1"}
	err := CheckGoRegression(CommandResult{Output: head, ExitCode: 0}, proof, true)
	if err == nil || !strings.Contains(err.Error(), "green at base") {
		t.Fatal("bug-fix proof: green at base did not report reason")
	}
	err = CheckGoRegression(CommandResult{Output: base, ExitCode: 1}, proof, false)
	if err == nil || !strings.Contains(err.Error(), "red at head") {
		t.Fatal("bug-fix proof: red at head did not report reason")
	}
}
