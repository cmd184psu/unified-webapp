package api

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/termsvc/client"
	"cmd184psu/unified-webapp/internal/termsvc/daemon"
	"cmd184psu/unified-webapp/internal/termsvc/proto"
)

// startTestTermd runs a termd in this process on a short temp socket and returns
// the socket path.
func startTestTermd(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "stt")
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "t.sock")
	d := daemon.New(sock, 0, 0)
	if err := d.Listen(sock); err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() { _ = d.Serve(context.Background()) }()
	t.Cleanup(func() {
		d.Close()
		_ = os.Remove(sock)
		_ = os.Remove(dir)
	})
	return sock
}

func readUntil(t *testing.T, p terminalProcess, want string) string {
	t.Helper()
	got := make(chan string, 1)
	go func() {
		var sb strings.Builder
		buf := make([]byte, 4096)
		for {
			n, err := p.Read(buf)
			sb.Write(buf[:n])
			if strings.Contains(sb.String(), want) || err != nil {
				got <- sb.String()
				return
			}
		}
	}()
	select {
	case s := <-got:
		return s
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %q", want)
		return ""
	}
}

// A seat on the terminal service has no tmux session: its browser terminal must
// attach through termd, relay what the person types and what the program prints,
// follow resizes, and end when the session ends.
func TestTermsvcSeatTerminalRelaysInputOutputResizeAndEnd(t *testing.T) {
	sock := startTestTermd(t)
	ctx := context.Background()
	c, err := client.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Create(ctx, proto.Spec{Name: "fb-1", Argv: []string{"/bin/sh", "-c", "cat"}}); err != nil {
		t.Fatal(err)
	}

	term, err := startTermsvcTerminal(sock, "fb-1", 80, 24)
	if err != nil {
		t.Fatalf("startTermsvcTerminal: %v", err)
	}
	defer term.Close()

	if _, err := term.Write([]byte("hello-from-the-browser\n")); err != nil {
		t.Fatal(err)
	}
	if out := readUntil(t, term, "hello-from-the-browser"); !strings.Contains(out, "hello-from-the-browser") {
		t.Fatalf("typed text never came back: %q", out)
	}
	if err := term.Resize(120, 40); err != nil {
		t.Fatalf("resize: %v", err)
	}

	waited := make(chan struct{})
	go func() { _ = term.Wait(); close(waited) }()
	if err := c.Kill(ctx, "fb-1"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-waited:
	case <-time.After(10 * time.Second):
		t.Fatal("Wait did not return after the session ended")
	}
}

func TestTermsvcSeatTerminalRefusesAMissingSession(t *testing.T) {
	sock := startTestTermd(t)
	if term, err := startTermsvcTerminal(sock, "nope", 80, 24); err == nil {
		term.Close()
		t.Fatal("attached to a session that does not exist")
	}
}

// seat_mux decides how a seat's terminal is opened.
func TestSeatMuxSocketReadsTheTermsvcSetting(t *testing.T) {
	cases := []struct {
		in   string
		sock string
		ok   bool
	}{
		{"termsvc:/opt/x/termd.sock", "/opt/x/termd.sock", true},
		{" termsvc:/a.sock ", "/a.sock", true},
		{"tmux", "", false},
		{"", "", false},
		{"termsvc:", "", false},
		{"termsvc:relative.sock", "", false},
	}
	for _, c := range cases {
		sock, ok := seatMuxSocket(c.in)
		if sock != c.sock || ok != c.ok {
			t.Errorf("seatMuxSocket(%q) = %q, %v; want %q, %v", c.in, sock, ok, c.sock, c.ok)
		}
	}
}

func TestSeatTerminalStarterFollowsSeatMux(t *testing.T) {
	sock := startTestTermd(t)
	c, err := client.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Create(context.Background(), proto.Spec{Name: "fb-1", Argv: []string{"/bin/sh", "-c", "cat"}}); err != nil {
		t.Fatal(err)
	}

	old := startSeatTerminal
	t.Cleanup(func() { startSeatTerminal = old })
	tmuxCalled := false
	startSeatTerminal = func(string, int, int) (terminalProcess, error) {
		tmuxCalled = true
		return nil, os.ErrNotExist
	}

	if _, err := seatTerminalStarter("tmux")("fb-1", 80, 24); err == nil || !tmuxCalled {
		t.Errorf("tmux seat_mux did not use the tmux starter (called=%v, err=%v)", tmuxCalled, err)
	}
	tmuxCalled = false
	term, err := seatTerminalStarter("termsvc:"+sock)("fb-1", 80, 24)
	if err != nil {
		t.Fatalf("termsvc seat_mux: %v", err)
	}
	term.Close()
	if tmuxCalled {
		t.Error("a termsvc seat_mux still went through tmux")
	}
}
