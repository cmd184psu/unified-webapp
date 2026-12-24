package daemon

import (
	"context"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/termsvc/proto"
)

// A seat's program has no window of its own. A browser that attaches reports its own focus
// ("focus in" ESC[I, "focus out" ESC[O) when the person clicks elsewhere on the page; a program
// that asked for focus reports (Freebuff does) then ignores typed text until the next focus-in.
// That left seats deaf to AF's own input after the lightbox closed. Focus reports from an
// attached client never reach the program.
func TestStripFocusReportsRemovesOnlyFocusReports(t *testing.T) {
	cases := map[string][2]string{
		"focus out":                    {"\x1b[O", ""},
		"focus in":                     {"\x1b[I", ""},
		"text around focus reports":    {"a\x1b[Ob\x1b[Ic", "abc"},
		"plain text is kept":           {"hello\r", "hello\r"},
		"arrow keys are kept":          {"\x1b[A\x1b[B\x1b[C\x1b[D", "\x1b[A\x1b[B\x1b[C\x1b[D"},
		"home and end are kept":        {"\x1bOH\x1bOF", "\x1bOH\x1bOF"},
		"mouse report is kept":         {"\x1b[<0;10;5M", "\x1b[<0;10;5M"},
		"shift-tab is kept":            {"\x1b[Z", "\x1b[Z"},
		"empty input stays empty":      {"", ""},
		"only a focus report is empty": {"\x1b[I\x1b[O", ""},
	}
	for name, c := range cases {
		if got := string(stripFocusReports([]byte(c[0]))); got != c[1] {
			t.Errorf("%s: stripFocusReports(%q) = %q, want %q", name, c[0], got, c[1])
		}
	}
}

// Through a real attach: the program receives the typed text and none of the focus reports.
func TestAttachedClientFocusReportsNeverReachTheProgram(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialDaemon(t, sock)
	ctx := context.Background()
	if err := c.Create(ctx, proto.Spec{Name: "foc", Argv: []string{"/bin/sh", "-c", "stty -echo; cat -v"}}); err != nil {
		t.Fatal(err)
	}
	viewer := dialDaemon(t, sock)
	conn, err := viewer.Attach(ctx, "foc", 80, 24, 0)
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	defer conn.Close()
	time.Sleep(200 * time.Millisecond)
	if _, err := conn.Write([]byte("\x1b[Oab\x1b[Icd\n")); err != nil {
		t.Fatal(err)
	}
	waitForClientCapture(t, c, "foc", "abcd")
	out, _ := c.Capture(ctx, "foc", 0)
	if strings.Contains(out, "^[[O") || strings.Contains(out, "^[[I") {
		t.Fatalf("a focus report reached the program: %q", out)
	}
}
