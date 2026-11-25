package model

import "testing"

func TestVerificationContractCompileInstructions(t *testing.T) {
	for _, tc := range []struct {
		name, prompt, acceptance, file string
		valid, requires                bool
	}{
		{"write tests", "Add a Go test for beaker production.", "R7: go test covers disorder", "commerce_test.go", true, false},
		{"runner mention", "Write the regression. The runner will run go test.", "R7: disorder reduces beakers", "commerce_test.go", true, false},
		{"imperative in criterion", "Write a test.", "R7: Run go test ./...", "commerce_test.go", false, false},
		{"unqualified paired proof", "Write a test that fails before the fix and passes after the fix.", "R7: disorder reduces beakers", "commerce_test.go", false, true},
		{"explicit proof", "Write the regression.", "R7: [regression:go] disorder reduces beakers", "commerce_test.go", true, true},
		{"missing Go test file", "Write the regression.", "R7: [regression:go] disorder reduces beakers", "commerce.go", false, true},
		{"C sharp legacy prose", "Write a regression that fails on base and passes on head.", "R7: disorder reduces beakers", "CommerceTests.cs", true, false},
		{"Python legacy prose", "Write a regression.", "R7: red/base and green/head evidence", "test_commerce.py", true, false},
		{"web legacy prose", "Add coverage.", "R7: fails on base and passes on head", "commerce.test.ts", true, false},
		{"Go source without test", "Write code and preserve red/base and green/head evidence.", "R7: disorder reduces beakers", "commerce.go", true, false},
		{"ineligible Go path", "Write a test that fails on base and passes on head.", "R7: disorder reduces beakers", "../commerce_test.go", true, false},
		{"file ignored by Go", "Write a test that fails on base and passes on head.", "R7: disorder reduces beakers", "_commerce_test.go", true, false},
		{"unsupported proof", "Write the regression.", "R7: [regression:other] disorder reduces beakers", "commerce_test.go", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckCompiledVerification(tc.prompt, []string{tc.acceptance}, []string{tc.file})
			if got := RequiresGoRegression(tc.prompt, []string{tc.acceptance}, []string{tc.file}); got != tc.requires {
				t.Errorf("requires Go proof = %v, want %v", got, tc.requires)
			}
			if (err == nil) != tc.valid {
				t.Fatalf("valid = %v, got %v", tc.valid, err)
			}
		})
	}
}
