package client

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/termsvc/daemon"
	"cmd184psu/unified-webapp/internal/termsvc/proto"
)

func startDaemon(t *testing.T) (string, *daemon.Daemon) {
	t.Helper()
	dir, err := os.MkdirTemp("", "ds")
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
				return sock, d
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("daemon socket not ready")
	return sock, d
}

func serveSilentConn(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	if _, err := r.ReadString('\n'); err != nil {
		return
	}
	if _, err := io.WriteString(conn, "{\"version\":1}\n"); err != nil {
		return
	}
	if _, err := r.ReadString('\n'); err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, r)
}

func startSilentDaemon(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ds")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveSilentConn(conn)
		}
	}()
	return sock
}

func dialClient(t *testing.T, sock string) *Client {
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

func readUntil(t *testing.T, conn net.Conn, want string) {
	t.Helper()
	defer conn.SetReadDeadline(time.Time{})
	var got strings.Builder
	buf := make([]byte, 4096)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if err := conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
			t.Fatalf("set read deadline: %v", err)
		}
		n, err := conn.Read(buf)
		if n > 0 {
			got.Write(buf[:n])
			if strings.Contains(got.String(), want) {
				return
			}
		}
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			if errors.Is(err, io.EOF) {
				break
			}
			t.Fatalf("read attach: %v (got %q)", err, got.String())
		}
	}
	t.Fatalf("attach output never contained %q; got %q", want, got.String())
}

func copyAndClose(dst, src net.Conn) {
	_, _ = io.Copy(dst, src)
	dst.Close()
}

func hasURL(urls []DetectedURL, want string) bool {
	for _, u := range urls {
		if u.URL == want {
			return true
		}
	}
	return false
}

func waitForClientURL(t *testing.T, c *Client, name, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var got []DetectedURL
	for time.Now().Before(deadline) {
		var err error
		got, err = c.URLs(context.Background(), name)
		if err != nil {
			t.Fatalf("urls: %v", err)
		}
		if hasURL(got, want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("urls never held %q; got %v", want, got)
}

func waitForClientListURL(t *testing.T, c *Client, name, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var got map[string][]DetectedURL
	for time.Now().Before(deadline) {
		var err error
		got, err = c.ListURLs(context.Background(), "")
		if err != nil {
			t.Fatalf("list urls: %v", err)
		}
		if hasURL(got[name], want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("list urls never held %q for %s; got %v", want, name, got)
}

func TestClientHandshakeRefusalAndAcceptance(t *testing.T) {
	sock, _ := startDaemon(t)
	c, err := DialVersion(sock, proto.ProtocolVersion+1)
	if err == nil {
		c.Close()
		t.Fatal("expected handshake refusal for newer client")
	}
	if !errors.Is(err, ErrProtocolVersion) {
		t.Fatalf("higher version error = %v, want ErrProtocolVersion", err)
	}
	older, err := DialVersion(sock, 0)
	if err != nil {
		t.Fatalf("older client rejected: %v", err)
	}
	older.Close()
}

func TestClientMissingSessionMapsToErrNoSession(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialClient(t, sock)
	if _, err := c.Capture(context.Background(), "nope", 0); !errors.Is(err, ErrNoSession) {
		t.Fatalf("capture error = %v, want ErrNoSession", err)
	}
	if _, err := c.Dead(context.Background(), "nope"); !errors.Is(err, ErrNoSession) {
		t.Fatalf("dead error = %v, want ErrNoSession", err)
	}
	if _, err := c.URLs(context.Background(), "nope"); !errors.Is(err, ErrNoSession) {
		t.Fatalf("urls error = %v, want ErrNoSession", err)
	}
	if _, err := c.Attach(context.Background(), "nope", 80, 24, 0); !errors.Is(err, ErrNoSession) {
		t.Fatalf("attach error = %v, want ErrNoSession", err)
	}
}

func TestClientAttachReattachSameClient(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialClient(t, sock)
	name := "reattach"
	spec := proto.Spec{Name: name, Argv: []string{"/bin/sh", "-c", "printf before; sleep 1; printf after; sleep 30"}}
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatalf("create: %v", err)
	}
	waitForClientCapture(t, c, name, "before")

	ac, err := c.Attach(context.Background(), name, 80, 24, 0)
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	readUntil(t, ac, "before")
	alive, err := c.Has(context.Background(), name)
	if err != nil || !alive {
		t.Fatalf("control connection unusable after attach: alive=%v err=%v", alive, err)
	}
	ac.Close()

	ac2, err := c.Attach(context.Background(), name, 80, 24, 0)
	if err != nil {
		t.Fatalf("reattach: %v", err)
	}
	defer ac2.Close()
	readUntil(t, ac2, "before")
}

func TestClientAttachPipePair(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialClient(t, sock)
	name := "pipesess"
	spec := proto.Spec{Name: name, Argv: []string{"/bin/sh", "-c", "printf hi; sleep 30"}}
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatalf("create: %v", err)
	}
	waitForClientCapture(t, c, name, "hi")

	ac, err := c.Attach(context.Background(), name, 80, 24, 0)
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	defer ac.Close()

	peer, local := net.Pipe()
	defer local.Close()
	go copyAndClose(peer, ac)
	readUntil(t, local, "hi")
}

func TestClientURLs(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialClient(t, sock)
	name := "urlsess"
	spec := proto.Spec{Name: name, Argv: []string{"/bin/sh", "-c", "printf 'see http://example.com/longpath'; sleep 30"}}
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatalf("create: %v", err)
	}
	waitForClientCapture(t, c, name, "longpath")
	waitForClientURL(t, c, name, "http://example.com/longpath")
}

func TestClientListURLs(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialClient(t, sock)
	name := "listurlsess"
	spec := proto.Spec{Name: name, Argv: []string{"/bin/sh", "-c", "printf 'go http://example.com/list\\n'; sleep 30"}}
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatalf("create: %v", err)
	}
	waitForClientCapture(t, c, name, "list")
	waitForClientListURL(t, c, name, "http://example.com/list")
}

func TestClientCallHonoursContext(t *testing.T) {
	sock, _ := startDaemon(t)
	c := dialClient(t, sock)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.List(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled List error = %v, want context.Canceled", err)
	}

	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()
	if _, err := c.List(expired, ""); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired List error = %v, want context.DeadlineExceeded", err)
	}
}

func TestClientCallCancelsBlockedRead(t *testing.T) {
	sock := startSilentDaemon(t)
	c, err := Dial(sock)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	timer := time.AfterFunc(100*time.Millisecond, cancel)
	defer timer.Stop()

	start := time.Now()
	if _, err := c.List(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("blocked List error = %v, want context.Canceled", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("blocked List took %v after cancel", time.Since(start))
	}
}

func TestClientCallBrokenAfterCancel(t *testing.T) {
	sock := startSilentDaemon(t)
	c, err := Dial(sock)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()

	ctx, cancel := context.WithCancel(context.Background())
	timer := time.AfterFunc(100*time.Millisecond, cancel)
	defer timer.Stop()

	_, firstErr := c.List(ctx, "")
	if !errors.Is(firstErr, context.Canceled) {
		t.Fatalf("first List error = %v, want context.Canceled", firstErr)
	}
	cancel()

	// A second call on the same broken client must not block or return a stale
	// reply; it returns the earlier error or a closed-connection error.
	callCtx, cancel2 := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel2()
	start := time.Now()
	_, secondErr := c.List(callCtx, "")
	if secondErr == nil {
		t.Fatal("second List on broken client returned no error")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("second List blocked for %v", time.Since(start))
	}
	if !errors.Is(secondErr, context.Canceled) && !strings.Contains(secondErr.Error(), "closed") {
		t.Fatalf("second List error = %v, want earlier or closed-connection error", secondErr)
	}
}
