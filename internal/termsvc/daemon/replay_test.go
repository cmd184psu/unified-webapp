package daemon

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/termsvc/proto"
)

// The replay a client gets on attach is history. A terminal query inside it asked its question
// long ago; the client's own terminal would answer it again and the stale answers would reach the
// program as typed input. So the replay drops queries, and keeps everything else.
func TestStripQueriesRemovesOnlyWhatSolicitsAnAnswer(t *testing.T) {
	keep := func(s string) [2]string { return [2]string{s, s} }
	cases := map[string][2]string{
		"background colour query (BEL)":    {"a\x1b]11;?\x07b", "ab"},
		"foreground colour query (ST)":     {"a\x1b]10;?\x1b\\b", "ab"},
		"palette query":                    {"a\x1b]4;1;?\x07b", "ab"},
		"colour being set is kept":         keep("a\x1b]11;rgb:00/00/00\x07b"),
		"device attributes":                {"\x1b[c\x1b[0c", ""},
		"secondary device attributes":      {"\x1b[>0c\x1b[>c", ""},
		"tertiary device attributes":       {"\x1b[=c", ""},
		"cursor position report request":   {"x\x1b[6ny", "xy"},
		"status request":                   {"\x1b[5n", ""},
		"private status request":           {"\x1b[?6n\x1b[?15n", ""},
		"mode query":                       {"\x1b[?2026$p\x1b[4$p", ""},
		"keyboard protocol query":          {"\x1b[?u", ""},
		"keyboard protocol push is kept":   keep("\x1b[>1u"),
		"keyboard protocol pop is kept":    keep("\x1b[<u"),
		"restore cursor is kept":           keep("\x1b[u"),
		"terminal version query":           {"\x1b[>0q\x1b[>q", ""},
		"window size report requests":      {"\x1b[14t\x1b[18t\x1b[16t", ""},
		"window title push is kept":        keep("\x1b[22;0t"),
		"status string query":              {"\x1bP$qm\x1b\\", ""},
		"colours and text are kept":        keep("\x1b[31mred\x1b[0m\r\nplain"),
		"cursor movement is kept":          keep("\x1b[10;20H\x1b[2J"),
		"queries between text, text stays": {"one\x1b[6ntwo\x1b]11;?\x07three", "onetwothree"},
	}
	for name, c := range cases {
		if got := string(stripQueries([]byte(c[0]))); got != c[1] {
			t.Errorf("%s: stripQueries(%q) = %q, want %q", name, c[0], got, c[1])
		}
	}
}

// Through a real attach: text printed before the attach is replayed, the query printed with it is not.
func TestAttachReplaysHistoryWithoutItsQueries(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialDaemon(t, sock)
	ctx := context.Background()

	script := `printf '\033]11;?\007\033[6nHISTORY-BEFORE-ATTACH\n'; cat`
	if err := c.Create(ctx, proto.Spec{Name: "hist", Argv: []string{"/bin/sh", "-c", script}}); err != nil {
		t.Fatal(err)
	}
	waitForClientCapture(t, c, "hist", "HISTORY-BEFORE-ATTACH")

	viewer := dialDaemon(t, sock)
	conn, err := viewer.Attach(ctx, "hist", 80, 24, 0)
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	defer conn.Close()

	var got bytes.Buffer
	buf := make([]byte, 4096)
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(deadline)
		n, err := conn.Read(buf)
		got.Write(buf[:n])
		if err != nil {
			break
		}
	}
	out := got.String()
	if !strings.Contains(out, "HISTORY-BEFORE-ATTACH") {
		t.Fatalf("the replay lost the history: %q", out)
	}
	if strings.Contains(out, "\x1b]11;?") || strings.Contains(out, "\x1b[6n") {
		t.Fatalf("the replay still carries the program's terminal queries: %q", out)
	}
}
