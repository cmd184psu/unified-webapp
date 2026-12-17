package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/termsvc/client"
	"cmd184psu/unified-webapp/internal/termsvc/daemon"
	"cmd184psu/unified-webapp/internal/termsvc/proto"
)

func startDaemon(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "td")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "t.sock")
	d := daemon.New(sock, 0, 0)
	if err := d.Listen(sock); err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() { _ = d.Serve(context.Background()) }()
	t.Cleanup(func() { d.Close() })
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(sock); err == nil {
			if c, err := net.Dial("unix", sock); err == nil {
				c.Close()
				return sock
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("daemon socket not ready")
	return sock
}

func dialClient(t *testing.T, sock string) *client.Client {
	t.Helper()
	c, err := client.Dial(sock)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func waitForCapture(t *testing.T, c *client.Client, name, want string) {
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

func TestTermctlList(t *testing.T) {
	sock := startDaemon(t)
	c := dialClient(t, sock)
	if err := c.Create(context.Background(), proto.Spec{Name: "alpha", Argv: []string{"/bin/sh", "-c", "sleep 30"}}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	tc := &termctl{in: strings.NewReader(""), out: &out, err: &out, socket: sock}
	if err := tc.run([]string{"list"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "alpha") {
		t.Fatalf("list output = %q", out.String())
	}
}

func TestTermctlNew(t *testing.T) {
	sock := startDaemon(t)
	var out bytes.Buffer
	tc := &termctl{in: strings.NewReader(""), out: &out, err: &out, socket: sock}
	if err := tc.run([]string{"new", "beta", "--", "/bin/sh", "-c", "printf hello; sleep 30"}); err != nil {
		t.Fatal(err)
	}
	c := dialClient(t, sock)
	waitForCapture(t, c, "beta", "hello")
}

func TestTermctlSend(t *testing.T) {
	sock := startDaemon(t)
	c := dialClient(t, sock)
	if err := c.Create(context.Background(), proto.Spec{Name: "gamma", Argv: []string{"/bin/sh", "-c", "cat"}}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	tc := &termctl{in: strings.NewReader(""), out: &out, err: &out, socket: sock}
	if err := tc.run([]string{"send", "gamma", "hi"}); err != nil {
		t.Fatal(err)
	}
	waitForCapture(t, c, "gamma", "hi")
}

func TestTermctlKeys(t *testing.T) {
	sock := startDaemon(t)
	c := dialClient(t, sock)
	if err := c.Create(context.Background(), proto.Spec{Name: "delta", Argv: []string{"/bin/sh", "-c", "sleep 30"}}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	tc := &termctl{in: strings.NewReader(""), out: &out, err: &out, socket: sock}
	if err := tc.run([]string{"keys", "delta", "C-c"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		dead, err := c.Dead(context.Background(), "delta")
		if err == nil && dead {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("session still alive after C-c")
}

func TestTermctlCapture(t *testing.T) {
	sock := startDaemon(t)
	c := dialClient(t, sock)
	if err := c.Create(context.Background(), proto.Spec{Name: "epsilon", Argv: []string{"/bin/sh", "-c", "printf captured; sleep 30"}}); err != nil {
		t.Fatal(err)
	}
	waitForCapture(t, c, "epsilon", "captured")
	var out bytes.Buffer
	tc := &termctl{in: strings.NewReader(""), out: &out, err: &out, socket: sock}
	if err := tc.run([]string{"capture", "epsilon"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "captured") {
		t.Fatalf("capture output = %q", out.String())
	}
}

func TestTermctlKill(t *testing.T) {
	sock := startDaemon(t)
	c := dialClient(t, sock)
	if err := c.Create(context.Background(), proto.Spec{Name: "zeta", Argv: []string{"/bin/sh", "-c", "sleep 30"}}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	tc := &termctl{in: strings.NewReader(""), out: &out, err: &out, socket: sock}
	if err := tc.run([]string{"kill", "zeta"}); err != nil {
		t.Fatal(err)
	}
	names, err := c.List(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if n == "zeta" {
			t.Fatal("session still listed after kill")
		}
	}
}

// syncBuffer is a bytes.Buffer safe for concurrent writes and reads.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// sendDetachAfterOutput waits for want in out, then sends Ctrl-] to inW and closes it.
func sendDetachAfterOutput(out *syncBuffer, inW *io.PipeWriter) {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(out.String(), "hi") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	inW.Write([]byte{0x1D})
	inW.Close()
}

func TestTermctlAttachPipePair(t *testing.T) {
	sock := startDaemon(t)
	c := dialClient(t, sock)
	if err := c.Create(context.Background(), proto.Spec{Name: "eta", Argv: []string{"/bin/sh", "-c", "printf hi; sleep 30"}}); err != nil {
		t.Fatal(err)
	}
	waitForCapture(t, c, "eta", "hi")
	inR, inW := io.Pipe()
	out := &syncBuffer{}
	tc := &termctl{in: inR, out: out, err: out, socket: sock}
	go sendDetachAfterOutput(out, inW)
	if err := tc.run([]string{"attach", "eta"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "hi") {
		t.Fatalf("attach output = %q", out.String())
	}
}

func TestTermctlUrls(t *testing.T) {
	sock := startDaemon(t)
	c := dialClient(t, sock)
	code := strings.Repeat("a", 80)
	url := "https://example.invalid/auth?code=" + code
	spec := proto.Spec{Name: "theta", Argv: []string{"/bin/sh", "-c", "printf 'see " + url + "'; sleep 30"}, Cols: 40}
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	waitForCapture(t, c, "theta", "example.invalid")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		urls, err := c.URLs(context.Background(), "theta")
		if err == nil && len(urls) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	var out bytes.Buffer
	tc := &termctl{in: strings.NewReader(""), out: &out, err: &out, socket: sock}
	if err := tc.run([]string{"urls", "theta"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), url) {
		t.Fatalf("urls output = %q, want %q", out.String(), url)
	}
}

func TestTermctlUnknownCommand(t *testing.T) {
	sock := startDaemon(t)
	var out bytes.Buffer
	tc := &termctl{in: strings.NewReader(""), out: &out, err: &out, socket: sock}
	err := tc.run([]string{"nope"})
	if err == nil {
		t.Fatal("expected error for unknown command")
	}
	if !strings.Contains(err.Error(), "unknown command") {
		t.Fatalf("err = %v", err)
	}
}

func TestTermctlStatusMissingSession(t *testing.T) {
	sock := startDaemon(t)
	var out bytes.Buffer
	tc := &termctl{in: strings.NewReader(""), out: &out, err: &out, socket: sock}
	err := tc.run([]string{"status", "no-such-session"})
	if err == nil {
		t.Fatal("expected error for missing session")
	}
	if !errors.Is(err, client.ErrNoSession) {
		t.Fatalf("err = %v, want ErrNoSession", err)
	}
}

func TestTermctlCaptureExtraArg(t *testing.T) {
	sock := startDaemon(t)
	c := dialClient(t, sock)
	if err := c.Create(context.Background(), proto.Spec{Name: "kappa", Argv: []string{"/bin/sh", "-c", "printf captured; sleep 30"}}); err != nil {
		t.Fatal(err)
	}
	waitForCapture(t, c, "kappa", "captured")
	var out bytes.Buffer
	tc := &termctl{in: strings.NewReader(""), out: &out, err: &out, socket: sock}
	err := tc.run([]string{"capture", "kappa", "extra"})
	if err == nil {
		t.Fatal("expected error for extra argument")
	}
}

// termctl finds the socket on its own: the environment first, then where the service installs it,
// then the historic default. Without this `termctl list` failed on a fresh shell with "no such
// file" because it looked in /tmp.
func TestResolveSocketPrefersTheEnvironmentThenTheInstalledSocket(t *testing.T) {
	installed := installedSockets[0]
	has := func(paths ...string) func(string) bool {
		return func(p string) bool {
			for _, q := range paths {
				if p == q {
					return true
				}
			}
			return false
		}
	}
	if got := resolveSocket("/run/mine.sock", has(installed)); got != "/run/mine.sock" {
		t.Errorf("the environment must win, got %q", got)
	}
	if got := resolveSocket("", has(installed)); got != installed {
		t.Errorf("with nothing set the installed socket must be used, got %q", got)
	}
	if got := resolveSocket("  ", has()); got != defaultSocket {
		t.Errorf("with nothing found the default must be named in the error, got %q", got)
	}
}

// list says whether each session is alive, so the seats to attach to are the live ones.
func TestTermctlListShowsEachSessionsState(t *testing.T) {
	sock := startDaemon(t)
	c := dialClient(t, sock)
	ctx := context.Background()
	if err := c.Create(ctx, proto.Spec{Name: "live", Argv: []string{"/bin/sh", "-c", "sleep 30"}}); err != nil {
		t.Fatal(err)
	}
	if err := c.Create(ctx, proto.Spec{Name: "gone", Argv: []string{"/bin/sh", "-c", "exit 0"}}); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if dead, _ := c.Dead(ctx, "gone"); dead {
			break
		}
	}
	var out bytes.Buffer
	tc := &termctl{in: strings.NewReader(""), out: &out, err: &out, socket: sock}
	if err := tc.run([]string{"list"}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.Contains(got, "live\talive") || !strings.Contains(got, "gone\tdead") {
		t.Fatalf("list output = %q, want each session with its state", got)
	}
}
