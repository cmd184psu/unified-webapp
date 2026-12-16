package daemon

import (
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/termsvc/proto"
)

func waitForCapture(t *testing.T, s *Session, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(s.Capture(0), want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("capture never contained %q; got %q", want, s.Capture(0))
}

// TestHelperProcess is the re-executed helper used by TestCaptureFullScreen.
// It draws a fixed 40x10 screen with cursor movement and colour escape codes,
// then blocks on stdin so the session stays alive.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" && os.Getenv("GO_WANT_FULLSCREEN_HELPER") != "1" {
		return
	}
	fmt.Print("\x1b[?25l\x1b[41m\x1b[2J\x1b[0m")
	for r := 1; r <= 10; r++ {
		fmt.Printf("\x1b[%d;1H\x1b[33mFS-ROW-%d\x1b[0m", r, r)
	}
	fmt.Print("\x1b[1;1H\x1b[32mFS-TOP-LEFT\x1b[0m")
	fmt.Print("\x1b[?7l")
	fmt.Printf("\x1b[10;26H\x1b[36mFS-BOTTOM-RIGHT\x1b[0m")
	io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

// TestCaptureFullScreen asserts Capture returns the final drawn screen as plain
// text using a full-screen Go helper program, on the current OS (AC2).
func TestCaptureFullScreen(t *testing.T) {
	argv := []string{os.Args[0], "-test.run=TestHelperProcess"}
	env := []string{"GO_WANT_HELPER_PROCESS=1"}
	s, err := Start(proto.Spec{Name: "fs", Argv: argv, Env: env, Cols: 40, Rows: 10}, 0)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _ = s.Kill() })

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got := s.Capture(0)
		if strings.Contains(got, "FS-TOP-LEFT") &&
			strings.Contains(got, "FS-ROW-5") &&
			strings.Contains(got, "FS-BOTTOM-RIGHT") {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("Capture(0) = %q", s.Capture(0))
}

// TestCaptureHistory asserts Capture returns the requested scrollback lines plus
// the visible screen as plain text.
func TestCaptureHistory(t *testing.T) {
	script := `i=1; while [ $i -le 40 ]; do printf "line-%02d\n" "$i"; i=$((i+1)); done`
	s, err := Start(proto.Spec{Name: "hist", Argv: []string{"/bin/sh", "-c", script}, Cols: 80, Rows: 24}, 0)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _ = s.Kill() })

	waitForDead(t, s)
	deadline := time.Now().Add(5 * time.Second)
	var visible string
	for time.Now().Before(deadline) {
		visible = s.Capture(0)
		if strings.HasPrefix(visible, "line-18\n") && strings.HasSuffix(visible, "line-40\n") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.HasPrefix(visible, "line-18\n") || !strings.HasSuffix(visible, "line-40\n") {
		t.Fatalf("Capture(0) did not show the final 23 lines: got %q", visible)
	}
	withHistory := s.Capture(5)
	want := "line-13\nline-14\nline-15\nline-16\nline-17\n" + visible
	if withHistory != want {
		t.Fatalf("Capture(5) = %q, want %q", withHistory, want)
	}
	if strings.Contains(withHistory, "line-12") {
		t.Fatalf("Capture(5) included a line older than the requested history: %q", withHistory)
	}
}
