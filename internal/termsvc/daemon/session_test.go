package daemon

import (
	"bytes"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/termsvc/proto"
)

func waitForRing(t *testing.T, s *Session, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(string(s.Ring.Read()), want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("ring never contained %q; got %q", want, string(s.Ring.Read()))
}

func waitForDead(t *testing.T, s *Session) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if s.Dead() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("session never became dead")
}

func TestStartUsesSpecEnvAsWholeEnvironment(t *testing.T) {
	s, err := Start(proto.Spec{Name: "env", Argv: []string{"/usr/bin/env"}, Env: []string{"ONLY=one"}}, 0)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _ = s.Kill() })

	waitForRing(t, s, "ONLY=one")
	out := string(s.Ring.Read())
	if strings.Contains(out, "PATH=") {
		t.Fatalf("session inherited daemon environment: %q", out)
	}
	if strings.TrimSpace(out) != "ONLY=one" {
		t.Fatalf("environment = %q, want only ONLY=one", out)
	}
}

func TestStartEmptyEnvDoesNotInherit(t *testing.T) {
	s, err := Start(proto.Spec{Name: "emptyenv", Argv: []string{"/usr/bin/env"}}, 0)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _ = s.Kill() })

	waitForDead(t, s)
	if out := string(s.Ring.Read()); strings.Contains(out, "=") {
		t.Fatalf("session inherited variables with empty Spec.Env: %q", out)
	}
}

func TestWaitLoopMarksDeadAndKill(t *testing.T) {
	s, err := Start(proto.Spec{Name: "exits", Argv: []string{"/bin/sh", "-c", "exit 0"}}, 0)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	waitForDead(t, s)

	k, err := Start(proto.Spec{Name: "killed", Argv: []string{"/bin/sh", "-c", "sleep 30"}}, 0)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if k.Dead() {
		t.Fatal("running session reported dead")
	}
	if err := k.Kill(); err != nil {
		t.Fatalf("kill: %v", err)
	}
	waitForDead(t, k)
}

func TestTagReadsStoredTags(t *testing.T) {
	s, err := Start(proto.Spec{Name: "tags", Argv: []string{"/bin/sh", "-c", "sleep 30"}, Tags: map[string]string{"role": "test"}}, 0)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _ = s.Kill() })

	if got := s.Tag("role"); got != "test" {
		t.Fatalf("Tag(role) = %q, want test", got)
	}
	if got := s.Tag("missing"); got != "" {
		t.Fatalf("Tag(missing) = %q, want empty", got)
	}
}

type attachBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *attachBuffer) write(p []byte) {
	b.mu.Lock()
	b.buf.Write(p)
	b.mu.Unlock()
}

func (b *attachBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func drainConn(conn net.Conn, out *attachBuffer, done chan<- struct{}) {
	buf := make([]byte, 4096)
	for {
		n, err := conn.Read(buf)
		if n > 0 {
			out.write(buf[:n])
		}
		if err != nil {
			close(done)
			return
		}
	}
}

func waitForBuffer(t *testing.T, b *attachBuffer, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(b.String(), want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("attach output never contained %q; got %q", want, b.String())
}

func TestAttachReplaysRingStreamsLiveAndDetachKeepsSessionAlive(t *testing.T) {
	s, err := Start(proto.Spec{Name: "attach", Argv: []string{"/bin/sh", "-c", "printf before; sleep 1; printf after; sleep 30"}}, 0)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _ = s.Kill() })
	waitForRing(t, s, "before")

	server, client := net.Pipe()
	var received attachBuffer
	readerDone := make(chan struct{})
	go drainConn(client, &received, readerDone)

	attachDone := make(chan error, 1)
	go func() {
		attachDone <- s.Attach(server)
	}()

	waitForBuffer(t, &received, "before")
	waitForBuffer(t, &received, "after")

	if err := client.Close(); err != nil {
		t.Fatalf("close client: %v", err)
	}
	select {
	case err := <-attachDone:
		if err != nil {
			t.Fatalf("attach returned error on detach: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("attach did not return after client disconnected")
	}
	<-readerDone

	if s.Dead() {
		t.Fatal("session died after client detached")
	}
	if got := string(s.Ring.Read()); !strings.Contains(got, "after") {
		t.Fatalf("ring after detach = %q, want it to keep capturing output", got)
	}
}

// TestSessionCaptureHistory asserts Session.Capture returns the requested scrollback
// plus the visible screen as plain text.
func TestSessionCaptureHistory(t *testing.T) {
	s, err := Start(proto.Spec{Name: "hist", Argv: []string{"/bin/sh", "-c", "printf '%s\\n' scroll1 scroll2 scroll3 scroll4 scroll5 top mid bot"}}, 0)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _ = s.Kill() })

	waitForRing(t, s, "bot")
	c := s.Capture(3)
	if !strings.Contains(c, "top\nmid\nbot") {
		t.Fatalf("Capture(history=3) does not contain top\\nmid\\nbot; got %q", c)
	}
}
