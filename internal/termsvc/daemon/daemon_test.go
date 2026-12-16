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

func TestDaemonHistoryLimitsCapture(t *testing.T) {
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
	waitForURL(t, c, "urlsess", "http://example.com/longpath")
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

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// waitForURL polls the urls reply until it holds want, and returns the URLs it saw.
func waitForURL(t *testing.T, c *Client, name, want string) []DetectedURL {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var got []DetectedURL
	for time.Now().Before(deadline) {
		var err error
		got, err = c.URLs(context.Background(), name)
		if err != nil {
			t.Fatalf("urls: %v", err)
		}
		for _, u := range got {
			if u.URL == want {
				return got
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("urls never held %q; got %v", want, got)
	return nil
}

const wrappedTestURL = "https://example.invalid/auth?code=abcdefghijklmnopqrstuvwxyz0123456789&state=xyz"

// A 40-column session whose program prints the URL with real newlines every 40 columns
// still reports the URL whole, with a timestamp.
func TestDaemonURLPrintedWithNewlinesAt40Columns(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialDaemon(t, sock)
	var script strings.Builder
	script.WriteString("printf 'Open this URL:\\n'; ")
	for i := 0; i < len(wrappedTestURL); i += 40 {
		end := i + 40
		if end > len(wrappedTestURL) {
			end = len(wrappedTestURL)
		}
		script.WriteString("printf '" + wrappedTestURL[i:end] + "\\n'; ")
	}
	script.WriteString("sleep 30")
	spec := proto.Spec{Name: "nl40", Cols: 40, Rows: 10, Argv: []string{"/bin/sh", "-c", script.String()}}
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatalf("create: %v", err)
	}
	got := waitForURL(t, c, "nl40", wrappedTestURL)
	if len(got) != 1 || got[0].At.IsZero() {
		t.Fatalf("urls = %v, want exactly the whole URL with a timestamp", got)
	}
}

// The same URL printed in one write that the emulator wraps at 40 columns.
func TestDaemonURLWrappedByTheEmulatorAt40Columns(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialDaemon(t, sock)
	spec := proto.Spec{Name: "wrap40", Cols: 40, Rows: 10, Argv: []string{"/bin/sh", "-c", "printf 'Open this URL: " + wrappedTestURL + "'; sleep 30"}}
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatalf("create: %v", err)
	}
	waitForURL(t, c, "wrap40", wrappedTestURL)
}

// A URL that arrives in two pieces is recorded once, whole, never as a partial URL.
func TestDaemonURLArrivingInChunksIsOneEntry(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialDaemon(t, sock)
	script := "printf 'see https://example.invalid/aut'; sleep 1; printf 'h?code=abc\\n'; sleep 30"
	spec := proto.Spec{Name: "chunks", Cols: 80, Rows: 10, Argv: []string{"/bin/sh", "-c", script}}
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatalf("create: %v", err)
	}
	got := waitForURL(t, c, "chunks", "https://example.invalid/auth?code=abc")
	if len(got) != 1 {
		t.Fatalf("urls = %v, want one entry", got)
	}
}

// The list reply carries each session's URLs with timestamps.
func TestDaemonListReplyCarriesSessionURLs(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialDaemon(t, sock)
	spec := proto.Spec{Name: "listurl", Cols: 80, Rows: 10, Argv: []string{"/bin/sh", "-c", "printf 'go to http://example.invalid/x\\n'; sleep 30"}}
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatalf("create: %v", err)
	}
	waitForURL(t, c, "listurl", "http://example.invalid/x")
	byName, err := c.ListURLs(context.Background(), "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	us := byName["listurl"]
	if len(us) != 1 || us[0].URL != "http://example.invalid/x" || us[0].At.IsZero() {
		t.Fatalf("session_urls = %v, want the URL with a timestamp", byName)
	}
}

func TestDaemonURLsUnknownSession(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialDaemon(t, sock)
	if _, err := c.URLs(context.Background(), "nope"); !errors.Is(err, proto.ErrNoSession) {
		t.Fatalf("urls error = %v, want ErrNoSession", err)
	}
}
func pad(s string, width int) string { return s + strings.Repeat(" ", width-len(s)) }

// A short, space-padded row that ends in a URL must not be glued to the following
// row, while a URL that wraps across full-width rows still rejoins into one row.
func TestRejoinWrappedLinesSpacePaddedRows(t *testing.T) {
	short := "see https://example.invalid/short"
	paddedShort := pad(short, 40)
	rows := rejoinWrappedLines(paddedShort+"\nhttps://example.invalid/other", 40)
	if len(rows) != 2 || rows[0] != short {
		t.Fatalf("rows = %v, want [%q, ...]", rows, short)
	}

	line := "Open this URL: " + "https://example.invalid/auth?code=abcdefghijklmnopqrstuvwxyz0123456789"
	var chunks []string
	for i := 0; i < len(line); i += 40 {
		end := i + 40
		if end > len(line) {
			end = len(line)
		}
		chunks = append(chunks, pad(line[i:end], 40))
	}
	got := rejoinWrappedLines(strings.Join(chunks, "\n"), 40)
	if len(got) != 1 || got[0] != line {
		t.Fatalf("rows = %v, want [%q]", got, line)
	}
}

func TestDetectURLsJoinsFullWidthRowsOfAnOpenURL(t *testing.T) {
	url := "https://example.invalid/auth?code=abcdefghijklmnopqrstuvwxyz"
	line := "Open this URL: " + url
	var rows []string
	for i := 0; i < len(line); i += 40 {
		end := i + 40
		if end > len(line) {
			end = len(line)
		}
		rows = append(rows, pad(line[i:end], 40))
	}
	got := DetectURLs(strings.Join(rows, "\n"), 40)
	if len(got) != 1 || got[0] != url {
		t.Fatalf("urls = %v, want [%s]", got, url)
	}
}

func TestDetectURLsDoesNotJoinAnOrdinaryFullRow(t *testing.T) {
	full := strings.Repeat("x", 40)
	text := full + "\n" + pad("https://example.invalid/a", 40)
	got := DetectURLs(text, 40)
	if len(got) != 1 || got[0] != "https://example.invalid/a" {
		t.Fatalf("urls = %v, want only the URL on the second row", got)
	}
}

func TestDetectURLsKeepsDistinctURLsAndOrder(t *testing.T) {
	text := "https://a.invalid/x https://a.invalid/xy\nhttps://a.invalid/x"
	got := DetectURLs(text, 0)
	if len(got) != 2 || got[0] != "https://a.invalid/x" || got[1] != "https://a.invalid/xy" {
		t.Fatalf("urls = %v, want x then xy once each", got)
	}
}

func TestURLTrackerKeepsTheLatestAndUpdatesTimes(t *testing.T) {
	tr := NewURLTracker(2)
	t0 := time.Unix(1000, 0)
	tr.Observe("https://a.invalid/1 https://a.invalid/2", 0, t0)
	tr.Observe("https://a.invalid/1", 0, t0.Add(time.Second))
	tr.Observe("https://a.invalid/3", 0, t0.Add(2*time.Second))
	got := tr.URLs()
	if len(got) != 2 || got[0].URL != "https://a.invalid/1" || !got[0].At.Equal(t0.Add(time.Second)) || got[1].URL != "https://a.invalid/3" {
		t.Fatalf("urls = %v, want 1 (seen again at +1s) then 3, the oldest dropped", got)
	}
}

func TestURLTrackerReplacesAPartialURLByTheWholeOne(t *testing.T) {
	tr := NewURLTracker(0)
	t0 := time.Unix(1000, 0)
	tr.Observe("see https://example.invalid/aut", 0, t0)
	tr.Observe("see https://example.invalid/auth?code=abc", 0, t0.Add(time.Second))
	got := tr.URLs()
	if len(got) != 1 || got[0].URL != "https://example.invalid/auth?code=abc" {
		t.Fatalf("urls = %v, want only the whole URL", got)
	}
}

func TestURLTrackerKeepsTwoDistinctURLsBothOnScreen(t *testing.T) {
	tr := NewURLTracker(0)
	tr.Observe("https://a.invalid/x https://a.invalid/xy", 0, time.Unix(1000, 0))
	if got := tr.URLs(); len(got) != 2 {
		t.Fatalf("urls = %v, want both", got)
	}
}

// A program that prints a URL and exits at once still has that URL recorded, because
// the final scan runs when the pty reaches EOF.
func TestDaemonURLPrintedJustBeforeExit(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialDaemon(t, sock)
	spec := proto.Spec{Name: "lasturl", Cols: 80, Rows: 10, Argv: []string{"/bin/sh", "-c", "printf 'https://example.invalid/last\\n'"}}
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatalf("create: %v", err)
	}
	waitForURL(t, c, "lasturl", "https://example.invalid/last")
}
