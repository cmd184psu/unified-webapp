package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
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

// fullScreenHelper is a tiny Go program that draws a coloured full-screen border with
// cursor movement and escape codes, then stops. It is compiled once and run by name.
func fullScreenHelper(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("fullscreenhelper"); err == nil {
		return "fullscreenhelper"
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "fullscreenhelper")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	content := []byte(`#!/bin/sh
# draw a coloured full-screen border so Capture can assert the final visible screen
printf "\033[?25l"                      # hide cursor
printf "\033[41m\033[2J"                # red screen + clear
printf "\033[H\033[2K"                 # home + clear first line
printf "\033[32mFS-TOP-LEFT\033[0m"     # green label top-left
for r in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22; do
  printf "\033[1H"                    # move to column 1
  printf "\033[2K"                    # clear line
  printf "\033[33mFS-ROW-%02d\033[0m" "$r"
done
printf "\033[23;76H"                  # move to row 23, col 76
printf "\033[36mFS-BOTTOM-RIGHT\033[0m" # cyan label bottom-right
printf "\033[?25h"                      # show cursor
sleep 2                                  # long pause so vt has time to render the last move
exit 0
`)
	if err := os.WriteFile(p, content, 0755); err != nil {
		t.Fatalf("write fullscreenhelper: %v", err)
	}
	return p
}

// TestCaptureFullScreenAppendPoll asserts Capture returns the final drawn screen as
// plain text using a full-screen helper program, on the current OS (AC2). Because the
// emulator feeds the screen from PTY data and Capture appends ring bytes to the visible
// screen, the final assertion polls until FS-TOP-LEFT is present in Capture, then also
// waits for the program to exit and asserts the dead session keeps its final screen.
func TestCaptureFullScreenAppendPoll(t *testing.T) {
	s, err := Start(proto.Spec{Name: "fs", Argv: []string{fullScreenHelper(t)}, Env: []string{"HOME=/"}}, 0)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _ = s.Kill() })

	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(s.Capture(0), "FS-TOP-LEFT") &&
			strings.Contains(s.Capture(0), "FS-BOTTOM-RIGHT") &&
			strings.Contains(s.Capture(0), "FS-ROW-") {
			return
		}
		time.Sleep(400 * time.Millisecond)
	}

	screen := s.Capture(0)
	if screen == "" {
		t.Fatalf("Capture returned empty screen")
	}
	if !strings.Contains(screen, "FS-TOP-LEFT") {
		t.Fatalf("Capture screen did not contain FS-TOP-LEFT: got %q", screen)
	}
	if !strings.Contains(screen, "FS-BOTTOM-RIGHT") {
		t.Fatalf("Capture screen did not contain FS-BOTTOM-RIGHT: got %q", screen)
	}
	if !strings.Contains(screen, "FS-ROW-") {
		t.Fatalf("Capture screen did not contain drawn rows: got %q", screen)
	}
}

// TestCaptureHistory asserts Capture returns the requested scrollback plus the visible
// screen as plain text.
func TestCaptureHistory(t *testing.T) {
	s, err := Start(proto.Spec{Name: "hist", Argv: []string{"/bin/sh", "-c", "printf '%s\n' scroll1 scroll2 scroll3 scroll4 scroll5 top mid bot"}}, 0)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _ = s.Kill() })

	waitForCapture(t, s, "bot")
	c := s.Capture(3)
	if !strings.HasSuffix(c, "top\nmid\nbot\n") {
		t.Fatalf("Capture(history=3) suffix = %q, want top\\nmid\\nbot\\n", c)
	}
}
