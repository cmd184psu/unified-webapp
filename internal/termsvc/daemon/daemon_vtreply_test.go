package daemon

import (
	"context"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/termsvc/proto"
)

// A TUI such as freebuff asks the terminal for its colours (OSC 11 ?) and waits for the
// answer. The emulator writes that answer to a pipe; if nothing reads it the emulator's
// Write blocks while the session lock is held and every capture, status and send on the
// session hangs. The answer must go back to the program, and the session must stay usable.
func TestTerminalQueryAnswersReachTheProgramAndNeverFreezeTheSession(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialDaemon(t, sock)
	ctx := context.Background()

	script := `stty raw -echo
printf '\033]11;?\033\\'
printf 'MARKER-AFTER-QUERY\n'
dd bs=1 count=5 2>/dev/null | od -An -c
printf 'GOT-ANSWER-END\n'
cat`
	if err := c.Create(ctx, proto.Spec{Name: "tui", Argv: []string{"/bin/sh", "-c", script}}); err != nil {
		t.Fatal(err)
	}

	done := make(chan string, 1)
	go func() {
		deadline := time.Now().Add(15 * time.Second)
		last := ""
		for time.Now().Before(deadline) {
			out, err := c.Capture(ctx, "tui", 0)
			if err == nil {
				last = out
				if strings.Contains(out, "GOT-ANSWER-END") {
					break
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		done <- last
	}()
	select {
	case out := <-done:
		if !strings.Contains(out, "MARKER-AFTER-QUERY") {
			t.Fatalf("the session never showed the text printed after the query; capture = %q", out)
		}
		// od -c prints the first five bytes of the reply: ESC ] 1 1 ;
		if !strings.Contains(out, "033   ]   1   1   ;") {
			t.Fatalf("the program did not receive the terminal's OSC 11 answer; capture = %q", out)
		}
	case <-time.After(25 * time.Second):
		t.Fatal("capture hung: a terminal query froze the session")
	}
}
