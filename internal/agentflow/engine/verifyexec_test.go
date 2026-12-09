package engine

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVerifyWebTouchRunsWebCommands(t *testing.T) {
	if !touchesWeb([]string{"web/foo.ts"}) {
		t.Fatal("a web/ path should trigger the web commands")
	}
}

func TestVerifyGoOnlySkipsWebCommands(t *testing.T) {
	if touchesWeb([]string{"main.go", "internal/x.go"}) {
		t.Fatal("a Go-only change should not trigger the web commands")
	}
}

func TestHasWebPackageJSON(t *testing.T) {
	dir := t.TempDir()
	if hasWebPackageJSON(dir) {
		t.Fatal("missing web/package.json should be false")
	}
	if err := os.MkdirAll(filepath.Join(dir, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "web", "package.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !hasWebPackageJSON(dir) {
		t.Fatal("present web/package.json should be true")
	}
}
