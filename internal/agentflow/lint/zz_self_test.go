package lint

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestLintSelf(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var failures []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		ext := strings.ToLower(filepath.Ext(name))
		if ext != ".go" && ext != ".ts" && ext != ".tsx" && ext != ".js" && ext != ".css" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		ex := ExtractorForPath(name)
		if ex == nil {
			continue
		}
		facts, err := ex.Extract(name, data)
		if err != nil {
			t.Fatalf("extract %s: %v", name, err)
		}
		for _, v := range Lint(facts) {
			failures = append(failures, v.File+":"+strconv.Itoa(v.Line)+": "+v.Rule)
		}
	}
	if len(failures) > 0 {
		t.Fatalf("lint violations:\n%s", strings.Join(failures, "\n"))
	}
}
