package daemon

import (
	"context"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/termsvc/proto"
)

// A full-screen program such as Freebuff reads a burst of bytes as one pasted chunk: a newline
// inside it is text, not Enter, and a command typed a moment before the next text is glued to
// it ("/newA new task..."). Text sent to a seat is therefore typed in small chunks with a short
// gap, and a key or text sent right after a write waits for the line to settle.
func TestSendTextIsTypedInPacedChunks(t *testing.T) {
	oldChunk, oldDelay, oldSettle := sendChunkRunes, sendChunkDelay, sendSettle
	sendChunkRunes, sendChunkDelay, sendSettle = 4, 20*time.Millisecond, 0
	t.Cleanup(func() { sendChunkRunes, sendChunkDelay, sendSettle = oldChunk, oldDelay, oldSettle })
	sock, d := startDaemon(t)
	c := dialDaemon(t, sock)
	ctx := context.Background()
	if err := c.Create(ctx, proto.Spec{Name: "pace", Argv: []string{"/bin/sh", "-c", "stty -echo; cat"}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	text := "0123456789abcdefghijklmnopqrstuvwxyzABCD" // 40 runes: 10 chunks of 4
	start := time.Now()
	if err := d.SendText("pace", text); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took < 150*time.Millisecond {
		t.Fatalf("40 runes were typed in %v, want them paced in chunks (9 gaps of 20ms)", took)
	}
	if err := d.SendText("pace", "\n"); err != nil {
		t.Fatal(err)
	}
	waitForClientCapture(t, c, "pace", text)
}

func TestSendTextKeepsMultiByteCharactersWhole(t *testing.T) {
	oldChunk, oldDelay, oldSettle := sendChunkRunes, sendChunkDelay, sendSettle
	sendChunkRunes, sendChunkDelay, sendSettle = 1, time.Millisecond, 0
	t.Cleanup(func() { sendChunkRunes, sendChunkDelay, sendSettle = oldChunk, oldDelay, oldSettle })
	sock, d := startDaemon(t)
	c := dialDaemon(t, sock)
	ctx := context.Background()
	if err := c.Create(ctx, proto.Spec{Name: "mb", Argv: []string{"/bin/sh", "-c", "stty -echo; cat"}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	if err := d.SendText("mb", "héllo wörld ✓\n"); err != nil {
		t.Fatal(err)
	}
	waitForClientCapture(t, c, "mb", "héllo wörld ✓")
}

func TestSendKeysWaitsForTheLastWriteToSettle(t *testing.T) {
	oldChunk, oldDelay, oldSettle := sendChunkRunes, sendChunkDelay, sendSettle
	sendChunkRunes, sendChunkDelay, sendSettle = 100, 0, 150*time.Millisecond
	t.Cleanup(func() { sendChunkRunes, sendChunkDelay, sendSettle = oldChunk, oldDelay, oldSettle })
	sock, d := startDaemon(t)
	c := dialDaemon(t, sock)
	ctx := context.Background()
	if err := c.Create(ctx, proto.Spec{Name: "gap", Argv: []string{"/bin/sh", "-c", "stty -echo; cat"}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if err := d.SendText("gap", "/new"); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := d.SendKeys("gap", []string{"Enter"}); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took < 120*time.Millisecond {
		t.Fatalf("Enter was pressed %v after the text, want it held for the settle time", took)
	}
}
