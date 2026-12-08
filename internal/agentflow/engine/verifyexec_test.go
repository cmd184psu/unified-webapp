package engine

import (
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
