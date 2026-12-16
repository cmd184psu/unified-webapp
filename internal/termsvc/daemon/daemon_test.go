package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/termsvc/proto"
)

func startDaemon(t *testing.T) (string, *Daemon) {
	t.Helper()
	dir, err := os.MkdirTemp("", "ds")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "t.sock")
	d := New(sock, 0, 0)
	if err := d.Listen(sock); err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() { _ = d.Serve(context.Background()) }()
	t.Cleanup(func() { d.Close() })
	// wait for socket
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(sock); err == nil {
			c, err := net.Dial("unix", sock)
			if err == nil {
				c.Close()
				return sock, d
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("daemon socket not ready")
	return sock, d
}

func dialDaemon(t *testing.T, sock string) *Client {
	t.Helper()
	c, err := Dial(sock)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func waitForClientCapture(t *testing.T, c *Client, name, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var out string
	for time.Now().Before(deadline) {
		var err error
		out, err = c.Capture(context.Background(), name, 0)
		if err == nil && strings.Contains(out, want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("capture never contained %q; got %q", want, out)
}

func TestDaemonSocketMode(t *testing.T) {
	sock, _ := startDaemon(t)
	info, err := os.Stat(sock)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("socket mode = %o, want 0600", info.Mode().Perm())
	}
}

func TestDaemonHandshakeRefusesNewerClient(t *testing.T) {
	sock, _ := startDaemon(t)
	// client claims newer version
	c, err := DialVersion(sock, proto.ProtocolVersion+1)
	if err == nil {
		c.Close()
		t.Fatal("expected handshake refusal for newer client")
	}
	// older client accepted
	c2, err := DialVersion(sock, 0)
	if err != nil {
		t.Fatalf("older client rejected: %v", err)
	}
	c2.Close()
}

func TestDaemonCreateEnvSendCapture(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialDaemon(t, sock)
	spec := proto.Spec{Name: "envsess", Argv: []string{"/bin/sh", "-c", "printf 'env=%s\\n' \"$ONLY\"; cat"}, Env: []string{"ONLY=one"}}
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatalf("create: %v", err)
	}
	waitForClientCapture(t, c, "envsess", "env=one")

	if err := c.SendText(context.Background(), "envsess", "hello\n"); err != nil {
		t.Fatalf("send_text: %v", err)
	}
	waitForClientCapture(t, c, "envsess", "hello")

	if err := c.SendKeys(context.Background(), "envsess", []string{"C-c"}); err != nil {
		t.Fatalf("send_keys: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		dead, err := c.Dead(context.Background(), "envsess")
		if err == nil && dead {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("session still alive after C-c")
}

func TestDaemonDetachReattachReplay(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialDaemon(t, sock)
	spec := proto.Spec{Name: "reattach", Argv: []string{"/bin/sh", "-c", "printf before; sleep 1; printf after; sleep 30"}}
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatalf("create: %v", err)
	}
	waitForClientCapture(t, c, "reattach", "before")

	ac, err := c.Attach(context.Background(), "reattach", 80, 24, 0)
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	buf := make([]byte, 4096)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		ac.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		n, _ := ac.Read(buf)
		if n > 0 && strings.Contains(string(buf[:n]), "after") {
			break
		}
	}
	ac.Close()

	c2 := dialDaemon(t, sock)
	alive, err := c2.Has(context.Background(), "reattach")
	if err != nil || !alive {
		t.Fatalf("session gone after detach: alive=%v err=%v", alive, err)
	}
	dead, err := c2.Dead(context.Background(), "reattach")
	if err != nil || dead {
		t.Fatalf("session dead after detach: dead=%v err=%v", dead, err)
	}

	// reattach and assert replay arrives on the attach stream
	ac2, err := c2.Attach(context.Background(), "reattach", 80, 24, 0)
	if err != nil {
		t.Fatalf("reattach: %v", err)
	}
	defer ac2.Close()
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		ac2.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		n, _ := ac2.Read(buf)
		if n > 0 && strings.Contains(string(buf[:n]), "before") {
			return
		}
	}
	t.Fatal("reattach stream did not replay earlier output")
}

func TestDaemonExitDeadListKill(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialDaemon(t, sock)
	spec := proto.Spec{Name: "exitsess", Argv: []string{"/bin/sh", "-c", "printf done; exit 0"}}
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatalf("create: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		d, err := c.Dead(context.Background(), "exitsess")
		if err == nil && d {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	dead, err := c.Dead(context.Background(), "exitsess")
	if err != nil || !dead {
		t.Fatalf("dead = %v, err=%v", dead, err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		cap, _ := c.Capture(context.Background(), "exitsess", 0)
		if strings.Contains(cap, "done") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cap, err := c.Capture(context.Background(), "exitsess", 0)
	if err != nil || !strings.Contains(cap, "done") {
		t.Fatalf("final screen missing done: %q err=%v", cap, err)
	}
	sessions, err := c.List(context.Background(), "")
	if err != nil || !contains(sessions, "exitsess") {
		t.Fatalf("list missing dead session: %v", sessions)
	}
	if err := c.Kill(context.Background(), "exitsess"); err != nil {
		t.Fatalf("kill: %v", err)
	}
	sessions, _ = c.List(context.Background(), "")
	if contains(sessions, "exitsess") {
		t.Fatalf("session still listed after kill: %v", sessions)
	}
	// second kill no error
	if err := c.Kill(context.Background(), "exitsess"); err != nil {
		t.Fatalf("second kill: %v", err)
	}
}

func TestDaemonMissingSessionErrors(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialDaemon(t, sock)
	if _, err := c.Capture(context.Background(), "nope", 0); !errors.Is(err, proto.ErrNoSession) {
		t.Fatalf("capture error = %v, want ErrNoSession", err)
	}
	if _, err := c.Dead(context.Background(), "nope"); !errors.Is(err, proto.ErrNoSession) {
		t.Fatalf("dead error = %v, want ErrNoSession", err)
	}
	has, err := c.Has(context.Background(), "nope")
	if err != nil || has {
		t.Fatalf("has = %v, err=%v, want false/nil", has, err)
	}
	// Attach switches the connection to streaming mode, so use a fresh one.
	ac := dialDaemon(t, sock)
	if _, err := ac.Attach(context.Background(), "nope", 80, 24, 0); !errors.Is(err, proto.ErrNoSession) {
		t.Fatalf("attach error = %v, want ErrNoSession", err)
	}
}

func TestDaemonFakeSSHNoTmux(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "ssh")
	content := "#!/bin/sh\nprintf 'fake-ssh-ok\\n'\n"
	if err := os.WriteFile(script, []byte(content), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	if _, err := exec.LookPath("tmux"); err == nil {
		t.Fatal("tmux unexpectedly on PATH")
	}
	argv, _ := SSHArgv()
	if len(argv) == 0 || argv[0] != "ssh" {
		t.Fatalf("SSHArgv = %v, want leading ssh", argv)
	}
	sock, _ := startDaemon(t)
	c := dialDaemon(t, sock)
	spec := proto.Spec{Name: "sshsess", Argv: argv, Env: []string{"FOO=bar"}}
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatalf("create: %v", err)
	}
	waitForClientCapture(t, c, "sshsess", "fake-ssh-ok")
}

func TestDaemonResize(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialDaemon(t, sock)
	spec := proto.Spec{Name: "sizesess", Argv: []string{"/bin/sh"}}
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := c.Resize(context.Background(), "sizesess", 100, 40); err != nil {
		t.Fatalf("resize: %v", err)
	}
	if err := c.SendText(context.Background(), "sizesess", "stty size\n"); err != nil {
		t.Fatalf("send_text: %v", err)
	}
	waitForClientCapture(t, c, "sizesess", "40 100")
	if err := c.Resize(context.Background(), "nope", 80, 24); !errors.Is(err, proto.ErrNoSession) {
		t.Fatalf("resize missing error = %v, want ErrNoSession", err)
	}
}

func TestDaemonTag(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialDaemon(t, sock)
	spec := proto.Spec{Name: "tagsess", Argv: []string{"/bin/sh", "-c", "sleep 30"}, Tags: map[string]string{"role": "test"}}
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := c.Tag(context.Background(), "tagsess", "role")
	if err != nil || got != "test" {
		t.Fatalf("tag = %q, err=%v, want test", got, err)
	}
	got, err = c.Tag(context.Background(), "tagsess", "missing")
	if err != nil || got != "" {
		t.Fatalf("absent tag = %q, err=%v, want empty/nil", got, err)
	}
	if _, err := c.Tag(context.Background(), "nope", "role"); !errors.Is(err, proto.ErrNoSession) {
		t.Fatalf("tag missing error = %v, want ErrNoSession", err)
	}
}

func TestDaemonHistoryLimitsCaptureAndURLs(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialDaemon(t, sock)
	spec := proto.Spec{Name: "histsess", Argv: []string{"/bin/sh", "-c", "printf abcdefghij; sleep 30"}}
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatalf("create: %v", err)
	}
	waitForClientCapture(t, c, "histsess", "abcdefghij")
	full, err := c.Capture(context.Background(), "histsess", 0)
	if err != nil || !strings.Contains(full, "abcdefghij") {
		t.Fatalf("full capture = %q, err=%v", full, err)
	}
	tail, err := c.Capture(context.Background(), "histsess", 4)
	if err != nil || !strings.Contains(tail, "ghij\n") {
		t.Fatalf("tail capture = %q, err=%v, want it to contain ghij\\n", tail, err)
	}
	// Attach history is explicitly rejected rather than ignored.
	ac := dialDaemon(t, sock)
	if _, err := ac.Attach(context.Background(), "histsess", 80, 24, 4); err == nil {
		t.Fatal("attach with history succeeded, want error")
	}

	uspec := proto.Spec{Name: "urlsess", Argv: []string{"/bin/sh", "-c", "printf 'see http://example.com/longpath'; sleep 30"}}
	if err := c.Create(context.Background(), uspec); err != nil {
		t.Fatalf("create: %v", err)
	}
	waitForClientCapture(t, c, "urlsess", "longpath")
	all, err := c.URLs(context.Background(), "urlsess", 0)
	if err != nil || !contains(all, "http://example.com/longpath") {
		t.Fatalf("urls = %v, err=%v", all, err)
	}
	truncated, err := c.URLs(context.Background(), "urlsess", 4)
	if err != nil || len(truncated) != 0 {
		t.Fatalf("short-history urls = %v, err=%v, want none", truncated, err)
	}
}

func TestDaemonServeStopsOnContextCancel(t *testing.T) {
	dir, err := os.MkdirTemp("", "ds")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "t.sock")
	d := New(sock, 0, 0)
	if err := d.Listen(sock); err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- d.Serve(ctx) }()
	cancel()
	select {
	case <-errCh:
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not return after context cancel")
	}
	d.Close()
}

func TestDaemonConcurrentCreateSameName(t *testing.T) {
	sock, _ := startDaemon(t)
	spec := proto.Spec{Name: "race", Argv: []string{"/bin/sh", "-c", "sleep 30"}}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cc, err := Dial(sock)
			if err != nil {
				errs <- err
				return
			}
			defer cc.Close()
			errs <- cc.Create(context.Background(), spec)
		}()
	}
	wg.Wait()
	close(errs)
	ok := 0
	for err := range errs {
		if err == nil {
			ok++
		}
	}
	if ok != 1 {
		t.Fatalf("successful creates = %d, want 1", ok)
	}
	c := dialDaemon(t, sock)
	alive, err := c.Has(context.Background(), "race")
	if err != nil || !alive {
		t.Fatalf("has = %v, err=%v, want true/nil", alive, err)
	}
	if err := c.Kill(context.Background(), "race"); err != nil {
		t.Fatalf("kill: %v", err)
	}
}

func TestDaemonMaxSessionsBound(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialDaemon(t, sock)
	for i := 0; i < DefaultMaxSessions; i++ {
		spec := proto.Spec{Name: fmt.Sprintf("msess%d", i), Argv: []string{"/bin/sh", "-c", "sleep 30"}}
		if err := c.Create(context.Background(), spec); err != nil {
			t.Fatalf("create %d: %v", i, err)
		}
	}
	overflow := proto.Spec{Name: "moverflow", Argv: []string{"/bin/sh", "-c", "sleep 30"}}
	if err := c.Create(context.Background(), overflow); err == nil {
		t.Fatal("creating the 65th session succeeded, want error")
	} else if !errors.Is(err, ErrTooManySessions) {
		t.Fatalf("65th create error = %v, want ErrTooManySessions", err)
	}
	for i := 0; i < DefaultMaxSessions; i++ {
		_ = c.Kill(context.Background(), fmt.Sprintf("msess%d", i))
	}
}

func TestDetectURLsRejoinsWrappedLines(t *testing.T) {
	long := "https://example.invalid/auth?code=" + strings.Repeat("abcde", 16)
	var lines []string
	for len(long) > 40 {
		lines = append(lines, long[:40])
		long = long[40:]
	}
	lines = append(lines, long)
	want := "https://example.invalid/auth?code=" + strings.Repeat("abcde", 16)
	got := DetectURLs(strings.Join(lines, "\n")+"\n", 40)
	if len(got) != 1 || got[0] != want {
		t.Fatalf("DetectURLs wrapped at 40 columns = %q, want [%q]", got, want)
	}
}

func TestURLTrackerKeepsRecentURLsWithTimestamps(t *testing.T) {
	tr := NewURLTracker(2)
	t0 := time.Unix(100, 0)
	tr.Observe("first http://one.invalid/a\n", 40, t0)
	tr.Observe("second https://two.invalid/b\n", 40, t0.Add(time.Second))
	tr.Observe("third https://three.invalid/c\n", 40, t0.Add(2*time.Second))
	got := tr.URLs()
	if len(got) != 2 {
		t.Fatalf("tracked urls = %v, want 2 most recent", got)
	}
	if got[0].URL != "https://two.invalid/b" || got[1].URL != "https://three.invalid/c" {
		t.Fatalf("tracked urls = %v, want two and three", got)
	}
	if !got[1].At.Equal(t0.Add(2 * time.Second)) {
		t.Fatalf("timestamp = %v, want %v", got[1].At, t0.Add(2*time.Second))
	}
}

func TestDaemonWrappedURLDetection(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialDaemon(t, sock)
	want := "https://example.invalid/auth?code=" + strings.Repeat("abcde", 16)
	spec := proto.Spec{
		Name: "wrappedurl",
		Argv: []string{"/bin/sh", "-c", fmt.Sprintf("printf '%%s' '%s'; sleep 30", want)},
		Cols: 40,
		Rows: 24,
	}
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatalf("create: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var got []string
	for time.Now().Before(deadline) {
		var err error
		got, err = c.URLs(context.Background(), "wrappedurl", 0)
		if err == nil && len(got) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("status URLs for 40-column wrapped URL = %q, want [%q]", got, want)
	}
	screen, err := c.Capture(context.Background(), "wrappedurl", 0)
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	if fromScreen := DetectURLs(screen, 40); len(fromScreen) != 1 || fromScreen[0] != want {
		t.Fatalf("DetectURLs(emulator output) = %q, want [%q]", fromScreen, want)
	}
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}
