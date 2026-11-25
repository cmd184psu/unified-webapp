package model

import "testing"

func TestVerificationContractCompileInstructions(t *testing.T) {
	for _, tc := range []struct {
		name, prompt, acceptance, file string
		valid                          bool
	}{
		{"write tests", "Add a Go test for beaker production.", "R7: go test covers disorder", "commerce_test.go", true},
		{"runner mention", "Write the regression. The runner will run go test.", "R7: disorder reduces beakers", "commerce_test.go", true},
		{"imperative in criterion", "Write a test.", "R7: Run go test ./...", "commerce_test.go", false},
		{"unqualified paired proof", "Write a test that fails before the fix and passes after the fix.", "R7: disorder reduces beakers", "commerce_test.go", false},
		{"explicit proof", "Write the regression.", "R7: [regression:go] disorder reduces beakers", "commerce_test.go", true},
		{"missing Go test file", "Write the regression.", "R7: [regression:go] disorder reduces beakers", "commerce.go", false},
		{"unsupported proof", "Write the regression.", "R7: [regression:other] disorder reduces beakers", "commerce_test.go", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckCompiledVerification(tc.prompt, []string{tc.acceptance}, []string{tc.file})
			if (err == nil) != tc.valid {
				t.Fatalf("valid = %v, got %v", tc.valid, err)
			}
		})
	}
}
