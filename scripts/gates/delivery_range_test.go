package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestDeliveryTestRangeReportsTopLevelTest pins the contract the delivery
// gate's named-test check relies on: for a named top-level test declaration
// the helper prints its full source range, including subtests, and it prints
// nothing for a name the file does not declare.
func TestDeliveryTestRangeReportsTopLevelTest(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "fixture_test.go")
	source := "package fixture\n\nimport \"testing\"\n\nfunc helper() {}\n\nfunc TestTarget(t *testing.T) {\n\tt.Run(\"sub\", func(t *testing.T) {})\n}\n"
	if err := os.WriteFile(file, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}

	run := func(name string) map[string]struct {
		Start int `json:"start"`
		End   int `json:"end"`
	} {
		t.Helper()
		cmd := exec.Command("go", "run", "delivery-test-range.go", name)
		cmd.Stdin = strings.NewReader(`["` + file + `"]`)
		output, err := cmd.Output()
		if err != nil {
			t.Fatalf("go run: %v", err)
		}
		var ranges map[string]struct {
			Start int `json:"start"`
			End   int `json:"end"`
		}
		if err := json.Unmarshal(output, &ranges); err != nil {
			t.Fatalf("output %q: %v", output, err)
		}
		return ranges
	}

	got := run("TestTarget")
	found, ok := got[file]
	if !ok {
		t.Fatalf("TestTarget not reported: %v", got)
	}
	if found.Start != 7 || found.End != 9 {
		t.Fatalf("TestTarget range = %d..%d, want 7..9", found.Start, found.End)
	}
	if missing := run("TestNotDeclared"); len(missing) != 0 {
		t.Fatalf("undeclared name reported: %v", missing)
	}
	// The helper matches any top-level function; the gate proves the named
	// test actually ran separately, so a non-test name is reported here too.
	if helper := run("helper"); helper[file].Start != 5 || helper[file].End != 5 {
		t.Fatalf("helper range = %v, want 5..5", helper[file])
	}
}
